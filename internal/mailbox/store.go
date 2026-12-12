package mailbox

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"

	"agent-messenger/internal/mailbox/dbgen"
	_ "modernc.org/sqlite"
)

// ErrConflict means the sender already used the request key with a different recipient or body.
var ErrConflict = errors.New("request key already used for a different message")

//go:embed schema.sql
var schema string

// Store persists messages in a local SQLite database.
type Store struct {
	db      *sql.DB
	queries *dbgen.Queries
}

// Open opens or creates the mailbox at path.
func Open(path string) (*Store, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve mailbox path: %w", err)
	}
	dsn := url.URL{
		Scheme:   "file",
		Path:     absolutePath,
		RawQuery: url.Values{"_pragma": {"journal_mode(WAL)"}}.Encode(),
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open mailbox: %w", err)
	}
	db.SetMaxOpenConns(1)

	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		db.Close()
		return nil, fmt.Errorf("read mailbox journal mode: %w", err)
	}
	if journalMode != "wal" {
		db.Close()
		return nil, fmt.Errorf("mailbox journal mode is %q, want wal", journalMode)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize mailbox schema: %w", err)
	}
	return &Store{db: db, queries: dbgen.New(db)}, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Send commits a message or returns the ID of an identical committed message.
func (s *Store) Send(ctx context.Context, from, to, key, body string) (id int64, created bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin send: %w", err)
	}
	defer tx.Rollback()
	queries := s.queries.WithTx(tx)

	id, err = queries.InsertMessage(ctx, dbgen.InsertMessageParams{
		Sender:     from,
		Recipient:  to,
		RequestKey: key,
		Body:       body,
	})
	switch {
	case err == nil:
		created = true
	case errors.Is(err, sql.ErrNoRows):
		stored, err := queries.GetMessageByRequestKey(ctx, dbgen.GetMessageByRequestKeyParams{
			Sender:     from,
			RequestKey: key,
		})
		if err != nil {
			return 0, false, fmt.Errorf("find existing message: %w", err)
		}
		if stored.Recipient != to || stored.Body != body {
			return 0, false, ErrConflict
		}
		id = stored.ID
	default:
		return 0, false, fmt.Errorf("insert message: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit send: %w", err)
	}
	return id, created, nil
}
