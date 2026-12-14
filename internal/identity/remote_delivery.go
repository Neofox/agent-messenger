package identity

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// ListenRemote replaces the previous detector. All approved rooms share
// one slot on the same fixed-size board as guest rooms.
func (r *Registry) ListenRemote(ctx context.Context, key string, reconnect bool) (GuestLease, error) {
	var lease GuestLease
	err := r.write(ctx, func(q *dbgen.Queries) error {
		digest := tokenDigest(key)
		id, err := q.RemoteListenerTarget(ctx, digest)
		if err != nil {
			return requiredRow(err)
		}
		_, signer, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		now := r.retentionTime(ctx)
		params := dbgen.EnrollRemoteListenerParams{
			AgentID: id, KeyDigest: digest, Seed: signer.Seed(),
			FirstExpiry: now.Add(24 * time.Hour).Unix(), Capacity: GuestWakeSlots,
		}
		if reconnect {
			params.AutoReconnect = 1
		}
		n, err := q.EnrollRemoteListener(ctx, params)
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrWakeCapacity
		}
		lease = guestLease(signer, params.FirstExpiry, reconnect, now)
		return nil
	})
	if err != nil {
		return GuestLease{}, err
	}
	return lease, nil
}

func (r *Registry) CurrentRemoteLease(ctx context.Context, key string) (GuestLease, error) {
	var lease GuestLease
	err := r.write(ctx, func(q *dbgen.Queries) error {
		row, err := q.RemoteEnrollment(ctx, tokenDigest(key))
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

// UnlistenRemote allows idempotent cleanup without revoking a newer lease.
func (r *Registry) UnlistenRemote(ctx context.Context, key, publicKey string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		digest := tokenDigest(key)
		if _, err := q.RemoteByKey(ctx, digest); err != nil {
			return requiredRow(err)
		}
		row, err := q.RemoteEnrollment(ctx, digest)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if guestPublicKey(ed25519.NewKeyFromSeed(row.Seed)) != publicKey {
			return nil
		}
		return q.RemoveRemoteListener(ctx, row.AgentID)
	})
}

func remoteListener(ctx context.Context, q *dbgen.Queries, key, publicKey string) (dbgen.LiveRemoteListener, error) {
	row, err := q.RemoteEnrollment(ctx, tokenDigest(key))
	if err != nil {
		return dbgen.LiveRemoteListener{}, requiredRow(err)
	}
	if guestPublicKey(ed25519.NewKeyFromSeed(row.Seed)) != publicKey {
		return dbgen.LiveRemoteListener{}, ErrDenied
	}
	return row, nil
}
