package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// Account is the verifier's view of an owner. Revision zero means unenrolled.
type Account struct {
	ID, Handle                   string
	Revision                     int64
	CredentialID, CredentialJSON []byte
}

// PasskeyUpdate describes a verified ceremony at a specific account revision.
type PasskeyUpdate struct {
	Handle, Kind                                     string
	Revision                                         int64
	CredentialID, CredentialJSON, NextRecoveryDigest []byte
}

// Session includes its secret Token only on issuance. ID is public.
type Session struct {
	Handle, ID, Token string
	Expires           time.Time
}

func lookupAccount(ctx context.Context, q *dbgen.Queries, handle string) (dbgen.OwnerAccount, error) {
	row, err := q.OwnerAccountByHandle(ctx, handle)
	if errors.Is(err, sql.ErrNoRows) {
		return dbgen.OwnerAccount{}, ErrDenied
	}
	return row, storeError(err)
}

func accountView(row dbgen.OwnerAccount) Account {
	return Account{
		ID: row.OwnerID, Handle: row.Handle, Revision: row.Revision,
		CredentialID: row.CredentialID, CredentialJSON: row.CredentialJson,
	}
}

// Account returns the credential and revision together for a new ceremony.
func (r *Registry) Account(ctx context.Context, handle string) (Account, error) {
	row, err := lookupAccount(ctx, r.queries, handle)
	if err != nil {
		return Account{}, err
	}
	return accountView(row), nil
}

// CheckRecovery checks the code against the exact revision returned to the verifier.
func (r *Registry) CheckRecovery(ctx context.Context, handle, code string) (Account, error) {
	row, err := lookupAccount(ctx, r.queries, handle)
	if err != nil {
		return Account{}, err
	}
	if row.Revision == 0 || subtle.ConstantTimeCompare(tokenDigest(code), row.RecoveryDigest) != 1 {
		return Account{}, ErrDenied
	}
	return accountView(row), nil
}

// CommitPasskey requires prior verification of the proof and any code. The
// revision check, credential change and session issuance commit together.
func (r *Registry) CommitPasskey(ctx context.Context, u PasskeyUpdate) (Session, error) {
	var s Session
	// Account ceremonies run outside the dashboard action lock. They do
	// not inspect content and must not advance the dashboard audit version.
	err := r.transaction(ctx, false, func(q *dbgen.Queries) error {
		row, err := lookupAccount(ctx, q, u.Handle)
		if err != nil {
			return err
		}
		if len(u.CredentialID) == 0 || len(u.CredentialJSON) == 0 {
			return ErrDenied
		}
		digest := u.NextRecoveryDigest
		switch u.Kind {
		case "setup":
			if row.Revision != 0 {
				return ErrDenied
			}
		case "recover":
			if row.Revision == 0 || bytes.Equal(row.CredentialID, u.CredentialID) || bytes.Equal(row.RecoveryDigest, digest) {
				return ErrDenied
			}
		case "login":
			if !bytes.Equal(row.CredentialID, u.CredentialID) {
				return ErrDenied
			}
			digest = row.RecoveryDigest
		default:
			return ErrDenied
		}
		if len(digest) != sha256.Size {
			return ErrDenied
		}
		n, err := q.UpdatePasskey(ctx, dbgen.UpdatePasskeyParams{
			OwnerID: row.OwnerID, Revision: u.Revision, CredentialID: u.CredentialID,
			CredentialJson: u.CredentialJSON, RecoveryDigest: digest,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		if u.Kind != "login" {
			if err := q.DeleteOwnerSessions(ctx, row.OwnerID); err != nil {
				return err
			}
		}
		now := r.now().UTC()
		if err := q.PurgeExpiredSessions(ctx, now.UnixNano()); err != nil {
			return err
		}
		s = Session{ID: newID(), Handle: row.Handle, Token: newToken(), Expires: now.Add(12 * time.Hour)}
		return q.CreateOwnerSession(ctx, dbgen.CreateOwnerSessionParams{
			ID: s.ID, OwnerID: row.OwnerID, TokenDigest: tokenDigest(s.Token), ExpiresNs: s.Expires.UnixNano(),
		})
	})
	if err != nil {
		return Session{}, err
	}
	return s, nil
}

// ResolveSession checks the absolute expiry without renewing the session.
func (r *Registry) ResolveSession(ctx context.Context, token string) (Session, error) {
	row, err := r.queries.SessionByDigest(ctx, dbgen.SessionByDigestParams{
		TokenDigest: tokenDigest(token), NowNs: r.now().UnixNano(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrDenied
	}
	if err != nil {
		return Session{}, storeError(err)
	}
	return Session{ID: row.ID, Handle: row.Handle, Expires: time.Unix(0, row.ExpiresNs).UTC()}, nil
}

// EndSession revokes only the supplied token, including on repeated sign-out.
func (r *Registry) EndSession(ctx context.Context, token string) error {
	return storeError(r.queries.DeleteSession(ctx, tokenDigest(token)))
}
