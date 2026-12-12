// Package identity manages synthetic local owners and their private audit history.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"time"

	"agent-messenger/internal/identity/dbgen"
	_ "modernc.org/sqlite"
)

// ErrDenied reports a rejected operation without disclosing account details.
var ErrDenied = errors.New("identity operation denied")

var errStore = errors.New("identity storage unavailable")

//go:embed schema.sql
var schema string

var canonicalName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Owner includes the management token issued by Bootstrap.
type Owner struct {
	ID, Handle, Token string
}

// Event is a committed entry in an owner's audit history.
// Sequence is its stable, one-based position in that owner's commit order.
type Event struct {
	Sequence                   int64
	At                         time.Time
	Kind, AgentID, Name, Scope string
}

type Registry struct {
	db      *sql.DB
	queries *dbgen.Queries
	now     func() time.Time
}

// Open opens or creates the registry file in the caller's private directory.
func Open(path string) (*Registry, error) {
	return openRegistry(path, true)
}

// OpenExisting requires an intact WAL registry. It neither creates the file
// nor installs a missing part of the schema.
func OpenExisting(path string) (*Registry, error) {
	return openRegistry(path, false)
}

func openRegistry(path string, create bool) (*Registry, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errStore
	}
	mode := "rw"
	if create {
		mode = "rwc"
	}
	dsn := url.URL{
		Scheme: "file", Path: abs,
		RawQuery: url.Values{
			"mode":    {mode},
			"_pragma": {"busy_timeout(5000)", "foreign_keys(ON)"},
			"_txlock": {"immediate"},
		}.Encode(),
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, errStore
	}
	journal := "PRAGMA journal_mode"
	if create {
		journal += "=WAL"
	}
	var journalMode string
	if err := db.QueryRow(journal).Scan(&journalMode); err != nil || journalMode != "wal" {
		db.Close()
		return nil, errStore
	}
	if create {
		_, err = db.Exec(schema)
	} else {
		err = validateRegistry(db)
	}
	if err != nil {
		db.Close()
		return nil, errStore
	}
	return &Registry{db: db, queries: dbgen.New(db), now: time.Now}, nil
}

// Compare SQLite's normalized definitions against a clean installation of
// the embedded schema, including indexes, constraints and any extra triggers.
func validateRegistry(db *sql.DB) error {
	reference, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return errStore
	}
	defer reference.Close()
	if _, err := reference.Exec(schema); err != nil {
		return errStore
	}
	const definitions = "SELECT group_concat(sql, char(0) ORDER BY name) FROM sqlite_schema"
	var want, got, check string
	var violations int
	if reference.QueryRow(definitions).Scan(&want) != nil ||
		db.QueryRow(definitions).Scan(&got) != nil || got != want ||
		db.QueryRow("PRAGMA quick_check").Scan(&check) != nil || check != "ok" ||
		db.QueryRow("SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&violations) != nil || violations != 0 {
		return errStore
	}
	return nil
}

// ProfileDigest binds the directory marker to both pinned owners and Muses.
// ProfileOwners orders by handle and joins the original identities.
func (r *Registry) ProfileDigest(ctx context.Context) ([sha256.Size]byte, error) {
	rows, err := r.queries.ProfileOwners(ctx)
	if err != nil || len(rows) != 2 || rows[0].Handle != "alex" || rows[1].Handle != "sam" {
		return [sha256.Size]byte{}, ErrDenied
	}
	h := sha256.New()
	for _, row := range rows {
		h.Write([]byte(row.OwnerID + "\x00" + row.MuseID + "\x00"))
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

// Close releases database connections and preserves the registry file.
func (r *Registry) Close() error {
	return storeError(r.db.Close())
}

// Keep implementation errors and driver diagnostics out of the public API.
func storeError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrDenied):
		return ErrDenied
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return errStore
	}
}

// write obtains the SQLite write lock before fn checks any mutable state.
func (r *Registry) write(ctx context.Context, fn func(*dbgen.Queries) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return storeError(err)
	}
	defer tx.Rollback()
	if err := fn(r.queries.WithTx(tx)); err != nil {
		return storeError(err)
	}
	return storeError(tx.Commit())
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newID() string    { return randomString(16) }
func newToken() string { return randomString(32) }

func tokenDigest(token string) []byte {
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}

func lookupOwner(ctx context.Context, q *dbgen.Queries, token string) (dbgen.OwnerByDigestRow, error) {
	owner, err := q.OwnerByDigest(ctx, tokenDigest(token))
	if errors.Is(err, sql.ErrNoRows) {
		return owner, ErrDenied
	}
	return owner, storeError(err)
}

func (r *Registry) appendEvent(ctx context.Context, q *dbgen.Queries, ownerID string, event Event) error {
	return q.AppendEvent(ctx, dbgen.AppendEventParams{
		OwnerID: ownerID, AtNs: r.now().UnixNano(), Kind: event.Kind,
		AgentID: event.AgentID, Name: event.Name, Scope: event.Scope,
	})
}

// Bootstrap creates both owners in one transaction and releases their tokens after commit.
func (r *Registry) Bootstrap(ctx context.Context, first, second string) ([2]Owner, error) {
	if first == second || !canonicalName.MatchString(first) || !canonicalName.MatchString(second) {
		return [2]Owner{}, ErrDenied
	}
	var owners [2]Owner
	err := r.write(ctx, func(q *dbgen.Queries) error {
		n, err := q.CountOwners(ctx)
		if err != nil {
			return err
		}
		if n != 0 {
			return ErrDenied
		}
		for i, handle := range [2]string{first, second} {
			owner := Owner{ID: newID(), Handle: handle, Token: newToken()}
			if err := q.CreateOwner(ctx, dbgen.CreateOwnerParams{
				ID: owner.ID, Handle: handle, TokenDigest: tokenDigest(owner.Token),
			}); err != nil {
				return err
			}
			if err := r.appendEvent(ctx, q, owner.ID, Event{Kind: "owner_created"}); err != nil {
				return err
			}
			owners[i] = owner
		}
		return nil
	})
	if err != nil {
		return [2]Owner{}, err
	}
	return owners, nil
}

// Audit returns the authenticated owner's events in commit order.
func (r *Registry) Audit(ctx context.Context, ownerToken string) ([]Event, error) {
	owner, err := lookupOwner(ctx, r.queries, ownerToken)
	if err != nil {
		return nil, err
	}
	rows, err := r.queries.OwnerEvents(ctx, owner.ID)
	if err != nil {
		return nil, storeError(err)
	}
	events := make([]Event, len(rows))
	for i, row := range rows {
		events[i] = Event{
			Sequence: int64(i) + 1, At: time.Unix(0, row.AtNs).UTC(), Kind: row.Kind,
			AgentID: row.AgentID, Name: row.Name, Scope: row.Scope,
		}
	}
	return events, nil
}
