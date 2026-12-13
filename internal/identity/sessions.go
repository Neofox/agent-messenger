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
	ID, Handle string
	Revision   int64
	Passkeys   []Passkey
}

const MaxPasskeys = 8

// Passkey.ID is a public management reference, separate from the authenticator ID.
type Passkey struct {
	ID                           string
	Created, Used                time.Time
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

func accountView(ctx context.Context, q *dbgen.Queries, row dbgen.OwnerAccount) (Account, error) {
	keys, err := q.OwnerPasskeys(ctx, row.OwnerID)
	if err != nil {
		return Account{}, err
	}
	if (row.Revision == 0) != (len(keys) == 0) || len(keys) > MaxPasskeys {
		return Account{}, ErrDenied
	}
	account := Account{ID: row.OwnerID, Handle: row.Handle, Revision: row.Revision}
	for _, key := range keys {
		account.Passkeys = append(account.Passkeys, Passkey{
			ID: key.ID, Created: time.Unix(0, key.CreatedNs).UTC(), Used: time.Unix(0, key.UsedNs).UTC(),
			CredentialID: key.CredentialID, CredentialJSON: key.CredentialJson,
		})
	}
	return account, nil
}

func (r *Registry) account(ctx context.Context, handle string, recovery []byte) (Account, error) {
	var account Account
	err := r.transaction(ctx, false, func(q *dbgen.Queries) error {
		row, err := lookupAccount(ctx, q, handle)
		if err != nil {
			return err
		}
		if recovery != nil && (row.Revision == 0 || subtle.ConstantTimeCompare(recovery, row.RecoveryDigest) != 1) {
			return ErrDenied
		}
		account, err = accountView(ctx, q, row)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return account, nil
}

// Account returns all credentials and their revision together for a new ceremony.
func (r *Registry) Account(ctx context.Context, handle string) (Account, error) {
	return r.account(ctx, handle, nil)
}

func (r *Registry) CheckRecovery(ctx context.Context, handle, code string) (Account, error) {
	return r.account(ctx, handle, tokenDigest(code))
}

func changedOne(n int64, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDenied
	}
	return nil
}

// Every successful verification advances the revision, including a counter
// update. Competing challenges cannot resurrect a removed key or old counter.
func (u PasskeyUpdate) apply(ctx context.Context, q *dbgen.Queries, row dbgen.OwnerAccount, now time.Time) error {
	if u.Revision != row.Revision || len(u.CredentialID) == 0 || len(u.CredentialID) > 1023 || len(u.CredentialJSON) == 0 {
		return ErrDenied
	}
	digest := row.RecoveryDigest
	switch u.Kind {
	case "setup", "recover":
		if (u.Kind == "setup") != (row.Revision == 0) || len(u.NextRecoveryDigest) != sha256.Size || bytes.Equal(digest, u.NextRecoveryDigest) {
			return ErrDenied
		}
		digest = u.NextRecoveryDigest
	case "login", "verify", "remove", "add":
		if row.Revision == 0 || len(u.NextRecoveryDigest) != 0 {
			return ErrDenied
		}
	default:
		return ErrDenied
	}
	if err := changedOne(q.UpdateAccountRevision(ctx, dbgen.UpdateAccountRevisionParams{
		OwnerID: row.OwnerID, Revision: row.Revision, RecoveryDigest: digest,
	})); err != nil {
		return err
	}
	switch u.Kind {
	case "login", "verify", "remove":
		return changedOne(q.UpdatePasskey(ctx, dbgen.UpdatePasskeyParams{
			OwnerID: row.OwnerID, CredentialID: u.CredentialID, CredentialJson: u.CredentialJSON, UsedNs: now.UnixNano(),
		}))
	default:
		// Insert before deleting prior keys to enforce uniqueness on recovery.
		return changedOne(q.CreatePasskey(ctx, dbgen.CreatePasskeyParams{
			ID: newID(), OwnerID: row.OwnerID, CredentialID: u.CredentialID, CredentialJson: u.CredentialJSON,
			CreatedNs: now.UnixNano(), UsedNs: now.UnixNano(),
		}))
	}
}

// ManagePasskey commits a verified assertion, an authorized registration or
// a removal. Changes never create or extend a session. Removing a key also
// signs out every session except the one verified with a remaining key.
func (r *Registry) ManagePasskey(ctx context.Context, u PasskeyUpdate, token, sessionID, target string) (Account, error) {
	var account Account
	err := r.transaction(ctx, false, func(q *dbgen.Queries) error {
		now := r.now().UTC()
		s, err := q.SessionByDigest(ctx, dbgen.SessionByDigestParams{TokenDigest: tokenDigest(token), NowNs: now.UnixNano()})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		if s.ID != sessionID || s.Handle != u.Handle || (u.Kind == "remove") != (target != "") ||
			(u.Kind != "add" && u.Kind != "verify" && u.Kind != "remove") {
			return ErrDenied
		}
		row, err := lookupAccount(ctx, q, s.Handle)
		if err != nil {
			return err
		}
		if err := u.apply(ctx, q, row, now); err != nil {
			return err
		}
		if u.Kind == "remove" {
			if err := changedOne(q.DeletePasskey(ctx, dbgen.DeletePasskeyParams{
				OwnerID: row.OwnerID, ID: target, CredentialID: u.CredentialID,
			})); err != nil {
				return err
			}
			if err := q.DeleteOtherOwnerSessions(ctx, dbgen.DeleteOtherOwnerSessionsParams{OwnerID: row.OwnerID, ID: s.ID}); err != nil {
				return err
			}
		}
		row.Revision++
		// This final check also rolls back additions beyond the account cap.
		account, err = accountView(ctx, q, row)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return account, nil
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
		if u.Kind != "setup" && u.Kind != "recover" && u.Kind != "login" {
			return ErrDenied
		}
		now := r.now().UTC()
		if err := u.apply(ctx, q, row, now); err != nil {
			return err
		}
		if u.Kind == "recover" {
			if err := q.DeleteOtherPasskeys(ctx, dbgen.DeleteOtherPasskeysParams{OwnerID: row.OwnerID, CredentialID: u.CredentialID}); err != nil {
				return err
			}
			if err := q.DeleteOtherOwnerSessions(ctx, dbgen.DeleteOtherOwnerSessionsParams{OwnerID: row.OwnerID}); err != nil {
				return err
			}
		}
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
