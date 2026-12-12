package mailbox

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestSend(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "mailbox.sqlite")
	store := openTestStore(t, path)

	id, created, err := store.Send(ctx, "a", "b", "k", "hi")
	if id != 1 || !created || err != nil {
		t.Fatalf("initial Send = (%d, %t, %v), want (1, true, nil)", id, created, err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close before reopen: %v", err)
	}
	store = openTestStore(t, path)

	var journalMode string
	if err := store.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("read journal mode after reopen: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("journal mode after reopen = %q, want wal", journalMode)
	}

	id, created, err = store.Send(ctx, "a", "b", "k", "hi")
	if id != 1 || created || err != nil {
		t.Fatalf("retry after reopen = (%d, %t, %v), want (1, false, nil)", id, created, err)
	}
	if _, _, err := store.Send(ctx, "a", "b", "k", "bye"); !errors.Is(err, ErrConflict) {
		t.Errorf("retry with changed body = %v, want ErrConflict", err)
	}
	if _, _, err := store.Send(ctx, "a", "a", "k", "hi"); !errors.Is(err, ErrConflict) {
		t.Errorf("retry with changed recipient = %v, want ErrConflict", err)
	}
	id, created, err = store.Send(ctx, "b", "a", "k", "hi")
	if id <= 1 || !created || err != nil {
		t.Errorf("Send from the other sender = (%d, %t, %v), want a new ID, true, nil", id, created, err)
	}
}

func TestSendConcurrent(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "mailbox.sqlite"))
	type result struct {
		id      int64
		created bool
		err     error
	}
	const calls = 8
	start := make(chan struct{})
	results := make(chan result, calls)
	for range calls {
		go func() {
			<-start
			id, created, err := store.Send(ctx, "a", "b", "k", "hi")
			results <- result{id: id, created: created, err: err}
		}()
	}
	close(start)

	var createdCount int
	for range calls {
		result := <-results
		if result.err != nil || result.id != 1 {
			t.Errorf("concurrent Send = (%d, %t, %v), want ID 1 and no error", result.id, result.created, result.err)
		}
		if result.created {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Errorf("concurrent Send created %d messages, want 1", createdCount)
	}
}

func TestSendFailure(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "mailbox.sqlite"))
	_, err := store.db.ExecContext(ctx, `
		CREATE TEMP TRIGGER abort_insert BEFORE INSERT ON messages
		WHEN NEW.request_key = 'k'
		BEGIN
			SELECT RAISE(ABORT, 'test insert failure');
		END
	`)
	if err != nil {
		t.Fatalf("install abort trigger: %v", err)
	}

	if id, created, err := store.Send(ctx, "a", "b", "k", "hi"); id != 0 || created || err == nil {
		t.Errorf("aborted Send = (%d, %t, %v), want (0, false, error)", id, created, err)
	}
	var count int
	err = store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM messages WHERE sender = ? AND request_key = ?", "a", "k").Scan(&count)
	if err != nil {
		t.Fatalf("count matching messages: %v", err)
	}
	if count != 0 {
		t.Errorf("aborted Send stored %d matching rows, want 0", count)
	}
}

func openTestStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store
}
