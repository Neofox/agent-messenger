package identity

import (
	"context"
	"crypto/sha256"
	"slices"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

// RuntimeOwner holds the management token for this process.
type RuntimeOwner struct {
	Handle, Token string
}

// OpenProfile requires the caller to hold the profile locks.
func OpenProfile(path string, marker [sha256.Size]byte, expected ...string) (*Registry, error) {
	return openRegistry(path, &marker, expected)
}

// ProfileDigest binds the directory marker to the original owner IDs and handles.
func (r *Registry) ProfileDigest(ctx context.Context) ([sha256.Size]byte, error) {
	return profileDigest(ctx, r.queries)
}

func profileOwners(ctx context.Context, q *dbgen.Queries) ([]dbgen.ProfileOwnersRow, error) {
	rows, err := q.ProfileOwners(ctx, MaxPasskeys)
	if err != nil {
		return nil, storeError(err)
	}
	n, err := q.CountOwners(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	if len(rows) < 1 || len(rows) > MaxOwners || int64(len(rows)) != n {
		return nil, ErrDenied
	}
	for _, row := range rows {
		if !clientapi.ValidName(row.Handle) || !clientapi.ValidID(row.OwnerID) {
			return nil, ErrDenied
		}
	}
	return rows, nil
}

func profileDigest(ctx context.Context, q *dbgen.Queries, expected ...string) ([sha256.Size]byte, error) {
	rows, err := profileOwners(ctx, q)
	if err != nil {
		return [sha256.Size]byte{}, errStore
	}
	// Reject a different startup configuration before any retention sweep.
	if len(expected) > 0 {
		if len(expected) != len(rows) {
			return [sha256.Size]byte{}, ErrDenied
		}
		for _, row := range rows {
			if !slices.Contains(expected, row.Handle) {
				return [sha256.Size]byte{}, ErrDenied
			}
		}
	}
	h := sha256.New()
	for _, row := range rows {
		h.Write([]byte(row.OwnerID + "\x00" + row.Handle + "\x00"))
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

// InitializeProfile pins the configured owners once, before any agents enroll.
func (r *Registry) InitializeProfile(ctx context.Context) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		n, err := q.MarkProfile(ctx)
		if err != nil {
			return err
		}
		if n < 1 || n > MaxOwners {
			return ErrDenied
		}
		return nil
	})
}

// ResumeProfile requires exclusive ownership of the profile. It replaces only
// runtime secrets, without creating grants or adding owner activity.
func (r *Registry) ResumeProfile(ctx context.Context) ([]RuntimeOwner, error) {
	var owners []RuntimeOwner
	err := r.write(ctx, func(q *dbgen.Queries) error {
		rows, err := profileOwners(ctx, q)
		if err != nil {
			return err
		}
		for _, row := range rows {
			o := RuntimeOwner{Handle: row.Handle, Token: newToken()}
			n, err := q.RebindOwner(ctx, dbgen.RebindOwnerParams{
				ID: row.OwnerID, TokenDigest: tokenDigest(o.Token),
			})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrDenied
			}
			owners = append(owners, o)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return owners, nil
}
