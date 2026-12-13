package dashboard

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"sync/atomic"
	"time"

	"agent-messenger/internal/identity"
)

// A detector has no vault access. It knows a verification key, never the
// guest bearer. Anonymous readers all get the same constant-size snapshot.
const guestWakeSlots = 16

var errWakeCapacity = errors.New("guest wake capacity reached")

type guestWake struct {
	// Registrations are ephemeral and protected by Service.mu. Public GETs
	// only load the last complete board and cannot trigger registry queries.
	registrations map[string]wakeRegistration
	latest        atomic.Pointer[wakeBoard]
}

type wakeRegistration struct {
	listener identity.GuestListener
	signer   ed25519.PrivateKey
	expires  time.Time
}

type wakeLease struct {
	PublicKey string    `json:"publicKey"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type wakeBoard struct {
	At     int64                  `json:"at"`
	Nonce  string                 `json:"nonce"`
	Proofs [guestWakeSlots]string `json:"proofs"`
}

func (s *Service) listenGuest(ctx context.Context, token string) (wakeLease, error) {
	listener, err := s.registry.GuestListener(ctx, token)
	if err != nil {
		return wakeLease{}, err
	}
	if s.wake.registrations == nil {
		s.wake.registrations = make(map[string]wakeRegistration)
	}
	if _, ok := s.wake.registrations[listener.PassID]; !ok && len(s.wake.registrations) >= guestWakeSlots {
		return wakeLease{}, errWakeCapacity
	}
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		return wakeLease{}, err
	}
	expires := time.Now().UTC().Add(24 * time.Hour)
	s.wake.registrations[listener.PassID] = wakeRegistration{listener, signer, expires}
	return wakeLease{base64.RawURLEncoding.EncodeToString(pub), expires}, nil
}

func (s *Service) unlistenGuest(ctx context.Context, token, publicKey string) error {
	listener, err := s.registry.GuestUnlisten(ctx, token)
	if err != nil {
		return err
	}
	// A retired detector may finish its cleanup after a replacement starts.
	if current, ok := s.wake.registrations[listener.PassID]; ok && current.listener == listener &&
		base64.RawURLEncoding.EncodeToString(current.signer.Public().(ed25519.PublicKey)) == publicKey {
		delete(s.wake.registrations, listener.PassID)
	}
	return nil
}

func (s *Service) maintainGuestWake(ctx context.Context) {
	ticks := time.NewTicker(5 * time.Second)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			s.publishGuestWake(ctx, time.Now())
		}
	}
}

func (s *Service) publishGuestWake(ctx context.Context, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	listeners := make([]identity.GuestListener, 0, len(s.wake.registrations))
	for id, r := range s.wake.registrations {
		if !now.Before(r.expires) {
			delete(s.wake.registrations, id)
			continue
		}
		listeners = append(listeners, r.listener)
	}
	var states []identity.GuestWakeState
	if len(listeners) > 0 {
		var err error
		states, err = s.registry.GuestPending(ctx, listeners)
		if err != nil {
			states = nil
		} // fail closed with cover until the next tick
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	b := wakeBoard{At: now.Unix(), Nonce: base64.RawURLEncoding.EncodeToString(nonce[:])}
	prefix := fmt.Sprintf("relay-park-wake-v1|%d|%s|", b.At, b.Nonce)
	for i := range b.Proofs {
		var signer ed25519.PrivateKey
		state := identity.GuestQuiet
		if i < len(states) {
			id := listeners[i].PassID
			state = states[i]
			if state == identity.GuestInactive {
				delete(s.wake.registrations, id)
			} else {
				signer = s.wake.registrations[id].signer
			}
		}
		// Use real, distinct signatures for padding too. Random bytes would
		// be distinguishable from Ed25519 signatures by their encoding.
		if signer == nil {
			_, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				return
			}
			signer = key
		}
		b.Proofs[i] = base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, []byte(prefix+string(state))))
	}
	// A key holder can identify their own proof. Mix in the cover slots
	// so its position does not reveal the number of other listeners.
	for i := len(b.Proofs) - 1; i > 0; i-- {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return
		}
		j := int(index.Int64())
		b.Proofs[i], b.Proofs[j] = b.Proofs[j], b.Proofs[i]
	}
	s.wake.latest.Store(&b)
}

func (s *Service) serveGuestWake(w http.ResponseWriter, r *http.Request) {
	if r.RequestURI != "/guest/wake" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !requireMethod(w, r, "GET") {
		return
	}
	if r.ContentLength != 0 || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	board := s.wake.latest.Load()
	if board == nil || time.Since(time.Unix(board.At, 0)).Abs() > 30*time.Second {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, board)
}
