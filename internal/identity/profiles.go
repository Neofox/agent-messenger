package identity

import (
	"context"
	"crypto/sha256"

	"agent-messenger/internal/identity/dbgen"
)

// RuntimeOwner holds the management token for this process.
type RuntimeOwner struct {
	Handle, Token string
}

// OpenProfile requires the caller to hold the profile locks.
func OpenProfile(path string, marker [sha256.Size]byte) (*Registry, error) {
	return openRegistry(path, false, &marker)
}

// ProfileDigest binds the directory marker to the original owner IDs and handles.
func (r *Registry) ProfileDigest(ctx context.Context) ([sha256.Size]byte, error) {
	return profileDigest(ctx, r.queries)
}

func profileOwners(ctx context.Context, q *dbgen.Queries) ([]dbgen.ProfileOwnersRow, error) {
	rows, err := q.ProfileOwners(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	if len(rows) != 2 || rows[0].Handle != "alex" || rows[1].Handle != "sam" {
		return nil, ErrDenied
	}
	return rows, nil
}

func profileDigest(ctx context.Context, q *dbgen.Queries) ([sha256.Size]byte, error) {
	rows, err := profileOwners(ctx, q)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	h := sha256.New()
	for _, row := range rows {
		h.Write([]byte(row.OwnerID + "\x00" + row.Handle + "\x00"))
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

// InitializeProfile pins the two owners once, before any agents enroll.
func (r *Registry) InitializeProfile(ctx context.Context) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		n, err := q.MarkProfile(ctx)
		if err != nil {
			return err
		}
		if n != 2 {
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
