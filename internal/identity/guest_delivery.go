package identity

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

const GuestWakeSlots = 16

var ErrWakeCapacity = errors.New("guest wake capacity reached")

// GuestLease is all a detector needs. It has no access to the guest inbox.
type GuestLease struct {
	PublicKey     string    `json:"publicKey"`
	ExpiresAt     time.Time `json:"expiresAt"`
	AutoReconnect bool      `json:"autoReconnect"`
}

type GuestWakeState string

const (
	GuestQuiet       GuestWakeState = "quiet"
	GuestWaitingMail GuestWakeState = "pending"
)

// GuestProof is private input to a single board publication.
type GuestProof struct {
	Signer ed25519.PrivateKey `json:"-"`
	State  GuestWakeState
	Lease  GuestLease
}

func guestPublicKey(signer ed25519.PrivateKey) string {
	return base64.RawURLEncoding.EncodeToString(signer.Public().(ed25519.PublicKey))
}

// Fixed enrollments have already been swept at the transaction's deadline.
// Standing consent always follows the original cadence, even after an outage.
func guestLease(signer ed25519.PrivateKey, firstExpiry int64, reconnect bool, now time.Time) GuestLease {
	const day = int64(24 * time.Hour / time.Second)
	end := firstExpiry
	if reconnect && now.Unix() >= end {
		end += ((now.Unix()-end)/day + 1) * day
	}
	return GuestLease{PublicKey: guestPublicKey(signer), ExpiresAt: time.Unix(end, 0).UTC(), AutoReconnect: reconnect}
}

// ListenGuest explicitly starts or replaces consent with a fresh signing key.
func (r *Registry) ListenGuest(ctx context.Context, key string, autoReconnect bool) (GuestLease, error) {
	var lease GuestLease
	err := r.write(ctx, func(q *dbgen.Queries) error {
		now := r.now()
		g, pair, err := guestRoom(ctx, q, key, now.UnixNano())
		if err != nil {
			return err
		}
		if _, err := runningRoom(ctx, q, "thread", pair.ID); err != nil {
			return err
		}
		_, signer, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		params := dbgen.EnrollGuestListenerParams{
			PassID: g.ID, ThreadID: pair.ID, KeyDigest: g.KeyDigest, Seed: signer.Seed(),
			FirstExpiry: now.Add(24 * time.Hour).Unix(), Capacity: GuestWakeSlots,
		}
		if autoReconnect {
			params.AutoReconnect = 1
		}
		n, err := q.EnrollGuestListener(ctx, params)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrWakeCapacity
		}
		lease = guestLease(signer, params.FirstExpiry, autoReconnect, now)
		return nil
	})
	if err != nil {
		return GuestLease{}, err
	}
	return lease, nil
}

// CurrentGuestLease recovers the public settings without recording consent.
func (r *Registry) CurrentGuestLease(ctx context.Context, key string) (GuestLease, error) {
	var lease GuestLease
	err := r.write(ctx, func(q *dbgen.Queries) error {
		row, err := q.GuestEnrollment(ctx, tokenDigest(key))
		if err != nil {
			return requiredRow(err)
		}
		lease = guestLease(ed25519.NewKeyFromSeed(row.Seed), row.FirstExpiry, row.AutoReconnect != 0, r.retentionTime(ctx))
		return nil
	})
	if err != nil {
		return GuestLease{}, err
	}
	return lease, nil
}

// UnlistenGuest accepts cleanup after expiry or a stop, but a retired
// detector cannot remove a replacement enrollment.
func (r *Registry) UnlistenGuest(ctx context.Context, key, publicKey string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		g, _, err := guestRoom(ctx, q, key, r.now().UnixNano())
		if err != nil {
			return err
		}
		row, err := q.GuestEnrollment(ctx, g.KeyDigest)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if guestPublicKey(ed25519.NewKeyFromSeed(row.Seed)) != publicKey {
			return nil
		}
		return q.RemoveGuestListener(ctx, g.ID)
	})
}

// GuestProofs checks retention, consent, room authorization and unread mail
// for both guest and remote listeners at the board's snapshot time.
func (r *Registry) GuestProofs(ctx context.Context, now time.Time) ([]GuestProof, error) {
	ctx = context.WithValue(ctx, retentionTimeKey{}, now)
	var proofs []GuestProof
	err := r.write(ctx, func(q *dbgen.Queries) error {
		rows, err := q.ListeningEndpoints(ctx)
		if err != nil {
			return err
		}
		proofs = make([]GuestProof, len(rows))
		for i, row := range rows {
			signer := ed25519.NewKeyFromSeed(row.Seed)
			state := GuestQuiet
			if row.Pending != 0 {
				state = GuestWaitingMail
			}
			proofs[i] = GuestProof{
				Signer: signer, State: state,
				Lease: guestLease(signer, row.FirstExpiry, row.AutoReconnect != 0, now),
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return proofs, nil
}
