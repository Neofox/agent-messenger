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
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
	_ "modernc.org/sqlite"
)

// ErrDenied reports a rejected operation without disclosing account details.
var ErrDenied = errors.New("identity operation denied")

var errStore = errors.New("identity storage unavailable")

//go:embed schema.sql
var schema string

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

// Open opens or creates an unmarked registry in the caller's private directory.
func Open(path string) (*Registry, error) {
	return openRegistry(path, nil, nil)
}

func openRegistry(path string, marker *[sha256.Size]byte, expected []string) (*Registry, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errStore
	}
	create := marker == nil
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
	var pages int
	if create && db.QueryRow("PRAGMA page_count").Scan(&pages) != nil {
		db.Close()
		return nil, errStore
	}
	fresh := create && pages == 0
	journal := "PRAGMA journal_mode"
	if fresh {
		journal += "=WAL"
	}
	var journalMode string
	if err := db.QueryRow(journal).Scan(&journalMode); err != nil || journalMode != "wal" {
		db.Close()
		return nil, errStore
	}
	if err := prepareRegistry(db, fresh, marker, expected); err != nil {
		db.Close()
		if errors.Is(err, ErrDenied) {
			return nil, ErrDenied
		}
		return nil, errStore
	}
	return &Registry{db: db, queries: dbgen.New(db), now: time.Now}, nil
}

// Install the schema only in an empty database. Validate every registry
// under the write lock before any owner credentials can be rebound.
func prepareRegistry(db *sql.DB, fresh bool, marker *[sha256.Size]byte, expected []string) error {
	ctx := context.Background()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if fresh {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
	}
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 14 {
		return errStore
	}
	if err := validateRegistry(tx); err != nil {
		return err
	}
	q := dbgen.New(tx)
	marked, err := q.HasProfile(ctx)
	if err != nil {
		return err
	}
	if (marked != 0) != (marker != nil) {
		return errStore
	}
	if marker != nil {
		actual, err := profileDigest(ctx, q, expected...)
		if err != nil {
			return err
		}
		if actual != *marker {
			return errStore
		}
	}
	if invalid, err := q.InvalidMemberships(ctx); err != nil || invalid != 0 {
		return errStore
	}
	if invalid, err := q.InvalidAutomation(ctx); err != nil || invalid != 0 {
		return errStore
	}
	if invalid, err := q.InvalidRemotes(ctx); err != nil || invalid != 0 {
		return errStore
	}
	if invalid, err := q.InvalidGuests(ctx, GuestWakeSlots); err != nil || invalid != 0 {
		return errStore
	}
	if invalid, err := q.InvalidPairs(ctx); err != nil || invalid != 0 {
		return errStore
	}
	if invalid, err := q.InvalidTasks(ctx, dbgen.InvalidTasksParams{
		Accepted: taskAccepted, Declined: taskDeclined, Cancelled: taskCancelled,
	}); err != nil || invalid != 0 {
		return errStore
	}
	if err := validateApprovals(ctx, q); err != nil {
		return errStore
	}
	if invalid, err := q.InvalidReadState(ctx); err != nil || invalid != 0 {
		return errStore
	}
	if invalid, err := q.InvalidGroups(ctx); err != nil || invalid != 0 {
		return errStore
	}
	if err := validateShares(ctx, q); err != nil {
		return errStore
	}
	if marker != nil {
		if _, err := expireContent(ctx, q, time.Now()); err != nil {
			return errStore
		}
	}
	return tx.Commit()
}

// Compare SQLite's normalized definitions against a clean installation of
// the embedded schema, including indexes, constraints and any extra triggers.
func validateRegistry(db *sql.Tx) error {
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
	case errors.Is(err, ErrWakeCapacity):
		return ErrWakeCapacity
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
	return r.transaction(ctx, true, fn)
}

func (r *Registry) transaction(ctx context.Context, sweep bool, fn func(*dbgen.Queries) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return storeError(err)
	}
	defer tx.Rollback()
	q := r.queries.WithTx(tx)
	var changed bool
	if sweep {
		changed, err = expireContent(ctx, q, r.retentionTime(ctx))
		if err != nil {
			return storeError(err)
		}
	}
	if fn == nil {
		return storeError(tx.Commit())
	}
	// A denied read, retry or decision may itself be the first operation
	// after a deadline. Keep cleanup while rolling back the entire action.
	if changed {
		if _, err := tx.ExecContext(ctx, "SAVEPOINT action"); err != nil {
			return storeError(err)
		}
	}
	if err := fn(q); err != nil {
		if !changed || (!errors.Is(err, ErrDenied) && !errors.Is(err, ErrWakeCapacity)) {
			return storeError(err)
		}
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO action"); err != nil {
			return storeError(err)
		}
		if err := tx.Commit(); err != nil {
			return storeError(err)
		}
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

const MaxOwners = 32

func ValidOwners(handles []string) bool {
	if len(handles) < 1 || len(handles) > MaxOwners {
		return false
	}
	seen := make(map[string]bool, len(handles))
	for _, handle := range handles {
		if !clientapi.ValidName(handle) || seen[handle] {
			return false
		}
		seen[handle] = true
	}
	return true
}

// Bootstrap creates all owners in one transaction and releases their tokens after commit.
func (r *Registry) Bootstrap(ctx context.Context, handles ...string) ([]Owner, error) {
	if !ValidOwners(handles) {
		return nil, ErrDenied
	}
	owners := make([]Owner, len(handles))
	err := r.write(ctx, func(q *dbgen.Queries) error {
		n, err := q.CountOwners(ctx)
		if err != nil {
			return err
		}
		if n != 0 {
			return ErrDenied
		}
		for i, handle := range handles {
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
		return nil, err
	}
	return owners, nil
}

// AuditVersion counts the authenticated owner's events after applying any
// due expirations in the same transaction.
func (r *Registry) AuditVersion(ctx context.Context, ownerToken string) (int64, error) {
	var version int64
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		version, err = q.CountOwnerEvents(ctx, owner.ID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

// Audit returns the authenticated owner's events in commit order.
func (r *Registry) Audit(ctx context.Context, ownerToken string) ([]Event, error) {
	var rows []dbgen.OwnerEventsRow
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		rows, err = q.OwnerEvents(ctx, owner.ID)
		return err
	})
	if err != nil {
		return nil, err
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
