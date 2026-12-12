package mailbox

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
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
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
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
	for i := range calls {
		var got result
		select {
		case got = <-results:
		case <-ctx.Done():
			t.Fatalf("received %d of %d Send results: %v", i, calls, ctx.Err())
		}
		if got.err != nil || got.id != 1 {
			t.Errorf("concurrent Send = (%d, %t, %v), want ID 1 and no error", got.id, got.created, got.err)
		}
		if got.created {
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

func TestPending(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "mailbox.sqlite"))
	var sent []Header
	for id := int64(1); id <= 21; id++ {
		key := fmt.Sprintf("k%d", id)
		gotID, created, err := store.Send(ctx, "a", "b", key, "hi")
		if gotID != id || !created || err != nil {
			t.Fatalf("Send with key %q = (%d, %t, %v), want (%d, true, nil)", key, gotID, created, err, id)
		}
		sent = append(sent, Header{ID: id, From: "a"})
	}

	checkPending(t, store, "b", sent[:20])
	checkPending(t, store, "a", []Header{})

	if err := store.Ack(ctx, "b", 1); err != nil {
		t.Fatalf("Ack(b, 1) = %v, want nil", err)
	}
	checkPending(t, store, "b", sent[1:])
}

func TestRecipient(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "mailbox.sqlite"))
	if id, created, err := store.Send(ctx, "a", "b", "k", "hi"); id != 1 || !created || err != nil {
		t.Fatalf("Send = (%d, %t, %v), want (1, true, nil)", id, created, err)
	}

	for _, tc := range []struct {
		name      string
		recipient string
		id        int64
	}{
		{name: "wrong recipient", recipient: "a", id: 1},
		{name: "unknown ID", recipient: "b", id: 999},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := store.Read(t.Context(), tc.recipient, tc.id); got != (Message{}) || !errors.Is(err, ErrNotFound) {
				t.Errorf("Read(%q, %d) = (id=%d, from=%q, bodyEmpty=%t, %v), want an empty message and ErrNotFound",
					tc.recipient, tc.id, got.ID, got.From, got.Body == "", err)
			}
			if err := store.Ack(t.Context(), tc.recipient, tc.id); !errors.Is(err, ErrNotFound) {
				t.Errorf("Ack(%q, %d) = %v, want ErrNotFound", tc.recipient, tc.id, err)
			}
		})
	}
	checkPending(t, store, "b", []Header{{ID: 1, From: "a"}})
}

func TestAck(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "mailbox.sqlite"))
	if id, created, err := store.Send(ctx, "a", "b", "k", "hi"); id != 1 || !created || err != nil {
		t.Fatalf("Send = (%d, %t, %v), want (1, true, nil)", id, created, err)
	}

	want := Message{ID: 1, From: "a", Body: "hi"}
	for attempt := 1; attempt <= 2; attempt++ {
		if got, err := store.Read(ctx, "b", 1); got != want || err != nil {
			t.Errorf("Read before Ack, attempt %d = (id=%d, from=%q, bodyMatches=%t, %v), want (%d, %q, true, nil)",
				attempt, got.ID, got.From, got.Body == want.Body, err, want.ID, want.From)
		}
		checkPending(t, store, "b", []Header{{ID: 1, From: "a"}})
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := store.Ack(ctx, "b", 1); err != nil {
			t.Errorf("Ack, attempt %d = %v, want nil", attempt, err)
		}
		checkPending(t, store, "b", []Header{})
	}
	if got, err := store.Read(ctx, "b", 1); got != want || err != nil {
		t.Errorf("Read after Ack = (id=%d, from=%q, bodyMatches=%t, %v), want (%d, %q, true, nil)",
			got.ID, got.From, got.Body == want.Body, err, want.ID, want.From)
	}
	if id, created, err := store.Send(ctx, "a", "b", "k", "hi"); id != 1 || created || err != nil {
		t.Errorf("Send retry after Ack = (%d, %t, %v), want (1, false, nil)", id, created, err)
	}
	checkPending(t, store, "b", []Header{})
}

func checkPending(t *testing.T, store *Store, recipient string, want []Header) {
	t.Helper()
	got, err := store.Pending(t.Context(), recipient)
	if err != nil || got == nil || !slices.Equal(got, want) {
		t.Errorf("Pending(%q) = (%#v, %v), want (%#v, nil)", recipient, got, err, want)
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
