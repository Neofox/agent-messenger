package api

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"agent-messenger/internal/mailbox"
)

func TestWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := fixtureStore(t)
		timing := Timing{Interval: time.Second, Timeout: 5 * time.Second}
		h := New(store, fixtureTokens(), timing)
		const endpoint = "/v1/wait"
		const pending = `{"pending":true}`
		a, b := "Bearer "+waitA, "Bearer "+waitB

		checkHTTP(t, h, "GET", endpoint, "", 403, "", "Bearer "+mailB)
		checkHTTP(t, h, "GET", endpoint, "", 401, "", "Bearer unknown")
		checkHTTP(t, h, "POST", endpoint, "", 405, "", b)
		start := time.Now()
		checkHTTP(t, h, "GET", endpoint, "", 204, "", b)
		if elapsed := time.Since(start); elapsed != timing.Timeout {
			t.Fatalf("empty wait took %v, want %v", elapsed, timing.Timeout)
		}

		// Let the wait finish its first query before the sender uses the same store.
		done := make(chan error, 1)
		go func() {
			time.Sleep(timing.Interval / 2)
			_, _, err := store.Send(t.Context(), "a", "b", "arrival", "Blue kite")
			done <- err
		}()
		start = time.Now()
		checkHTTP(t, h, "GET", endpoint, "", 200, pending, b)
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(timing.Timeout):
			t.Fatal("sender did not finish")
		}
		if elapsed := time.Since(start); elapsed != timing.Interval {
			t.Fatalf("notification took %v, want first recheck at %v", elapsed, timing.Interval)
		}

		// The previous response was discarded. The same notification is still pending.
		start = time.Now()
		defaults := New(store, fixtureTokens(), Timing{})
		checkHTTP(t, defaults, "GET", endpoint, "", 200, pending, b)
		if !time.Now().Equal(start) {
			t.Fatal("already pending mail was not reported immediately")
		}
		checkHTTP(t, h, "GET", endpoint, "", 204, "", a)
		checkHTTP(t, h, "POST", "/v1/messages/1/ack", "", 204, "", "Bearer "+mailB)
		checkHTTP(t, defaults, "GET", endpoint, "", 204, "", b)
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		checkHTTP(t, h, "GET", endpoint, "", 500, "", b)
	})
}

func TestWaitFailedInsert(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mail.sqlite")
	store, err := mailbox.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fail_insert AFTER INSERT ON messages
		BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}

	h := New(store, fixtureTokens(), Timing{Interval: time.Millisecond, Timeout: 10 * time.Millisecond})
	checkHTTP(t, h, "POST", "/v1/messages", payload("b", "aborted", "Blue kite"), 500, "", "Bearer "+mailA)
	checkHTTP(t, h, "GET", "/v1/inbox", "", 200, `{"items":[]}`, "Bearer "+mailB)
	checkHTTP(t, h, "GET", "/v1/wait", "", 204, "", "Bearer "+waitB)
}

func TestWaitCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := fixtureStore(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := wait(ctx, store, "b", Timing{Interval: time.Hour, Timeout: 2 * time.Hour})
			done <- err
		}()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("wait finished before cancellation: %v", err)
		default:
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("wait returned %v, want context.Canceled", err)
			}
		case <-time.After(time.Second):
			t.Fatal("cancellation did not release wait")
		}

		h := New(store, fixtureTokens(), Timing{})
		checkHTTP(t, h, "POST", "/v1/messages", payload("b", "after-cancel", "Blue kite"), 201, `{"id":1}`, "Bearer "+mailA)
		checkHTTP(t, h, "GET", "/v1/messages/1", "", 200, `{"id":1,"from":"a","body":"Blue kite"}`, "Bearer "+mailB)
	})
}
