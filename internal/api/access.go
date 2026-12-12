package api

import (
	"context"
	"maps"
	"net/http"

	"agent-messenger/internal/mailbox"
)

// Admit acquires a grant for the requested scope or returns an HTTP denial status.
// An empty token counts a missing or malformed credential against the shared limit.
type Admit func(ctx context.Context, token string, waitOnly bool) (Grant, int)

// Grant identifies an admitted request. Context follows the request and may
// also be cancelled on loss of authority. Do rechecks authority and executes
// its callback synchronously under that authority, or returns a denial status.
// Release finishes the grant once the handler returns.
type Grant struct {
	Agent   string
	Context context.Context
	Do      func(func()) int
	Release func()
}

func (g Grant) check(w http.ResponseWriter, f func()) bool {
	if status := g.Do(f); status != 0 {
		w.WriteHeader(status)
		return false
	}
	return true
}

// New constructs a handler with a snapshot of the test credentials.
func New(store *mailbox.Store, tokens map[string]Principal, timing Timing) http.Handler {
	fixtures := maps.Clone(tokens)
	return NewAuthorized(store, func(ctx context.Context, token string, waitOnly bool) (Grant, int) {
		p := fixtures[token]
		if !paired(p.Agent) {
			return Grant{}, http.StatusUnauthorized
		}
		if p.WaitOnly != waitOnly {
			return Grant{}, http.StatusForbidden
		}
		return Grant{
			Agent:   p.Agent,
			Context: ctx,
			Do: func(f func()) int {
				f()
				return 0
			},
			Release: func() {},
		}, 0
	}, timing)
}
