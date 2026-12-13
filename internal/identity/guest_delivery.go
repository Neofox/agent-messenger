package identity

import (
	"context"
	"crypto/sha256"

	"agent-messenger/internal/identity/dbgen"
)

// GuestListener binds a board enrollment to the exact room and credential
// that opted in. A pass keeps its ID across credential transfers.
type GuestListener struct {
	PassID string
	thread string
	digest [sha256.Size]byte
}

// GuestWakeState is the only information needed to update the wake board.
type GuestWakeState string

const (
	GuestInactive    GuestWakeState = ""
	GuestQuiet       GuestWakeState = "quiet"
	GuestWaitingMail GuestWakeState = "pending"
)

func (r *Registry) guestDeliveryRoom(ctx context.Context, q *dbgen.Queries, key string, automated bool) (dbgen.GuestPass, dbgen.LivePair, error) {
	g, pair, err := guestRoom(ctx, q, key, r.now().UnixNano())
	if err == nil && automated {
		_, err = runningRoom(ctx, q, "thread", pair.ID)
	}
	return g, pair, err
}

// GuestListener authenticates enrollment for a running room.
func (r *Registry) GuestListener(ctx context.Context, key string) (GuestListener, error) {
	return r.guestListener(ctx, key, true)
}

// GuestUnlisten authenticates removal even when automation has stopped.
func (r *Registry) GuestUnlisten(ctx context.Context, key string) (GuestListener, error) {
	return r.guestListener(ctx, key, false)
}

func (r *Registry) guestListener(ctx context.Context, key string, automated bool) (GuestListener, error) {
	var listener GuestListener
	err := r.write(ctx, func(q *dbgen.Queries) error {
		g, pair, err := r.guestDeliveryRoom(ctx, q, key, automated)
		if err != nil {
			return err
		}
		listener = GuestListener{PassID: g.ID, thread: pair.ID, digest: [sha256.Size]byte(g.KeyDigest)}
		return nil
	})
	if err != nil {
		return GuestListener{}, err
	}
	return listener, nil
}

// GuestPending takes one snapshot after retention. Only an exact match
// can replace GuestInactive, including when an old key is reused elsewhere.
func (r *Registry) GuestPending(ctx context.Context, listeners []GuestListener) ([]GuestWakeState, error) {
	states := make([]GuestWakeState, len(listeners))
	if len(listeners) == 0 {
		return states, nil
	}
	// Restrict the query to indexed thread IDs, then match each complete
	// listener below. Neither SQL list alone binds a digest to its room.
	query := dbgen.ListeningGuestsParams{
		Threads: make([]string, len(listeners)),
		Digests: make([][]byte, len(listeners)),
	}
	for i := range listeners {
		query.Threads[i] = listeners[i].thread
		query.Digests[i] = listeners[i].digest[:]
	}
	err := r.write(ctx, func(q *dbgen.Queries) error {
		rows, err := q.ListeningGuests(ctx, query)
		if err != nil {
			return err
		}
		live := make(map[GuestListener]GuestWakeState, len(rows))
		for _, row := range rows {
			listener := GuestListener{PassID: row.ID, thread: row.ThreadID, digest: [sha256.Size]byte(row.KeyDigest)}
			state := GuestQuiet
			if row.Pending != 0 {
				state = GuestWaitingMail
			}
			live[listener] = state
		}
		for i, listener := range listeners {
			states[i] = live[listener]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return states, nil
}
