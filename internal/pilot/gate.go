// Package pilot controls the local two-owner rehearsal.
package pilot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"sync"
	"time"

	"agent-messenger/internal/api"
)

// Credentials are returned to the enrolling client only.
type Credentials struct {
	Mailbox string
	Wait    string
}

type credential struct {
	digest  [sha256.Size]byte
	expires time.Time
	ctx     context.Context
	cancel  context.CancelFunc
}

func (c *credential) interrupt() {
	if c.cancel != nil {
		c.cancel()
	}
}

func (c *credential) revoke() {
	c.interrupt()
	*c = credential{}
}

func (c *credential) issue(expires time.Time) string {
	c.revoke()
	var secret [32]byte
	rand.Read(secret[:])
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	c.digest = sha256.Sum256([]byte(token))
	c.expires = expires
	c.ctx, c.cancel = context.WithDeadline(context.Background(), expires)
	return token
}

type owner struct {
	enrolled      bool
	mailbox, wait credential
	waiting       bool
	attempts      int
}

func (o *owner) scope(waitOnly bool) *credential {
	if waitOnly {
		return &o.wait
	}
	return &o.mailbox
}

// Gate survives HTTP restarts. Its mutex orders authorization changes and
// short mailbox operations. It is never held during a poll or socket I/O.
type Gate struct {
	mu                 sync.Mutex
	owners             map[string]*owner
	deadline           time.Time
	tokenTTL           time.Duration
	timer              *time.Timer
	done               chan struct{}
	withdrawn, stopped bool
	window             time.Time
	attempts           int
}

func NewGate(lifetime, tokenTTL time.Duration) (*Gate, error) {
	if lifetime <= 0 || tokenTTL <= 0 {
		return nil, errors.New("durations must be positive")
	}
	now := time.Now()
	g := &Gate{
		owners:   map[string]*owner{"a": {}, "b": {}},
		deadline: now.Add(lifetime),
		tokenTTL: tokenTTL,
		done:     make(chan struct{}),
		window:   now,
	}
	// Even an immediate expiry must see the initialized timer.
	g.mu.Lock()
	g.timer = time.AfterFunc(time.Until(g.deadline), g.Stop)
	g.mu.Unlock()
	return g, nil
}

func (g *Gate) expiry(now time.Time) time.Time {
	if expires := now.Add(g.tokenTTL); expires.Before(g.deadline) {
		return expires
	}
	return g.deadline
}

var errUnavailable = errors.New("owner or trial unavailable")

func (g *Gate) active(now time.Time) bool {
	return !g.withdrawn && !g.stopped && now.Before(g.deadline)
}

func (g *Gate) Enroll(agent string) (Credentials, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	o := g.owners[agent]
	if o == nil || o.enrolled || !g.active(now) {
		return Credentials{}, errUnavailable
	}
	o.enrolled = true
	expires := g.expiry(now)
	return Credentials{Mailbox: o.mailbox.issue(expires), Wait: o.wait.issue(expires)}, nil
}

func (g *Gate) Rotate(agent string, waitOnly bool) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	o := g.owners[agent]
	if o == nil || !o.enrolled || !g.active(now) {
		return "", errUnavailable
	}
	return o.scope(waitOnly).issue(g.expiry(now)), nil
}

func (g *Gate) Revoke(agent string, waitOnly bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	o := g.owners[agent]
	if o == nil || !o.enrolled || !g.active(time.Now()) {
		return errUnavailable
	}
	o.scope(waitOnly).revoke()
	return nil
}

// Withdraw ends the pair while the server remains available for denial checks.
func (g *Gate) Withdraw(agent string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	o := g.owners[agent]
	if o == nil || !o.enrolled || !g.active(time.Now()) {
		return errUnavailable
	}
	g.withdrawn = true
	for _, o := range g.owners {
		o.mailbox.interrupt()
		o.wait.interrupt()
	}
	return nil
}

func (g *Gate) Waiting(agent string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	o := g.owners[agent]
	return o != nil && o.waiting
}

func (g *Gate) Done() <-chan struct{} { return g.done }

func (g *Gate) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return
	}
	g.stopped = true
	g.timer.Stop()
	for _, o := range g.owners {
		o.mailbox.revoke()
		o.wait.revoke()
	}
	close(g.done)
}

// Charge unknown attempts only against the fixed shared budget. Identified
// attempts also count against their owner, including scope and overlap errors.
func (g *Gate) identify(digest [sha256.Size]byte, now time.Time) (string, *owner, int) {
	if elapsed := now.Sub(g.window); elapsed >= time.Second {
		g.window = g.window.Add(elapsed.Truncate(time.Second))
		g.attempts = 0
		for _, o := range g.owners {
			o.attempts = 0
		}
	}
	if g.attempts >= 120 {
		return "", nil, http.StatusTooManyRequests
	}
	g.attempts++
	for agent, o := range g.owners {
		if o.enrolled && (o.mailbox.digest == digest || o.wait.digest == digest) {
			if o.attempts >= 30 {
				return "", nil, http.StatusTooManyRequests
			}
			o.attempts++
			return agent, o, 0
		}
	}
	return "", nil, http.StatusUnauthorized
}

func (g *Gate) authorize(o *owner, digest [sha256.Size]byte, waitOnly bool, now time.Time) int {
	c := o.scope(waitOnly)
	if c.digest != digest {
		if other := o.scope(!waitOnly); other.digest == digest && now.Before(other.expires) {
			return http.StatusForbidden
		}
		return http.StatusUnauthorized
	}
	if !now.Before(c.expires) {
		return http.StatusUnauthorized
	}
	if g.withdrawn || !g.owners["a"].enrolled || !g.owners["b"].enrolled {
		return http.StatusForbidden
	}
	return 0
}

func (g *Gate) Admit(ctx context.Context, token string, waitOnly bool) (api.Grant, int) {
	digest := sha256.Sum256([]byte(token))
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	agent, o, status := g.identify(digest, now)
	if status != 0 {
		return api.Grant{}, status
	}
	if status := g.authorize(o, digest, waitOnly, now); status != 0 {
		return api.Grant{}, status
	}
	if waitOnly {
		if o.waiting {
			return api.Grant{}, http.StatusTooManyRequests
		}
		o.waiting = true
	}
	request, cancel := context.WithCancel(ctx)
	unlink := context.AfterFunc(o.scope(waitOnly).ctx, cancel)
	return api.Grant{
		Agent:   agent,
		Context: request,
		Do: func(f func()) int {
			g.mu.Lock()
			defer g.mu.Unlock()
			if status := g.authorize(o, digest, waitOnly, time.Now()); status != 0 {
				return status
			}
			f()
			return 0
		},
		Release: sync.OnceFunc(func() {
			unlink()
			cancel()
			if waitOnly {
				g.mu.Lock()
				o.waiting = false
				g.mu.Unlock()
			}
		}),
	}, 0
}
