package identity

import (
	"context"
	"crypto/sha256"

	"agent-messenger/internal/identity/dbgen"
)

// RuntimeOwner holds process-local keys. SendKey is empty without an active send grant.
type RuntimeOwner struct {
	Handle, Token, MuseID, SendKey string
}

// OpenProfile requires the caller to hold the profile locks. It verifies
// the pinned identities before upgrading an intact version-zero registry.
func OpenProfile(path string, marker [sha256.Size]byte) (*Registry, error) {
	return openRegistry(path, false, &marker)
}

// ProfileDigest binds the directory marker to both pinned owners and Muses.
// ProfileOwners orders by handle and joins the original identities.
func (r *Registry) ProfileDigest(ctx context.Context) ([sha256.Size]byte, error) {
	return profileDigest(ctx, r.queries)
}

func profileDigest(ctx context.Context, q *dbgen.Queries) ([sha256.Size]byte, error) {
	n, err := q.CountOwners(ctx)
	if err != nil || n != 2 {
		return [sha256.Size]byte{}, ErrDenied
	}
	rows, err := q.ProfileOwners(ctx)
	if err != nil || len(rows) != 2 || rows[0].Handle != "alex" || rows[1].Handle != "sam" {
		return [sha256.Size]byte{}, ErrDenied
	}
	h := sha256.New()
	for _, row := range rows {
		h.Write([]byte(row.OwnerID + "\x00" + row.MuseID + "\x00"))
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

// InitializeProfile pins both owner and Muse identities once, after seeding.
func (r *Registry) InitializeProfile(ctx context.Context) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		count, err := q.CountOwners(ctx)
		if err != nil {
			return err
		}
		if count != 2 {
			return ErrDenied
		}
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
		count, err := q.CountOwners(ctx)
		if err != nil {
			return err
		}
		rows, err := q.ProfileOwners(ctx)
		if err != nil {
			return err
		}
		if count != 2 || len(rows) != 2 {
			return ErrDenied
		}
		for _, row := range rows {
			o := RuntimeOwner{Handle: row.Handle, MuseID: row.MuseID, Token: newToken()}
			n, err := q.RebindOwner(ctx, dbgen.RebindOwnerParams{
				ID: row.OwnerID, TokenDigest: tokenDigest(o.Token),
			})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrDenied
			}
			key := newToken()
			n, err = q.RebindMuseSend(ctx, dbgen.RebindMuseSendParams{
				AgentID: o.MuseID, TokenDigest: tokenDigest(key),
			})
			if err != nil {
				return err
			}
			if n == 1 {
				o.SendKey = key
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
