package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func openTestRegistry(t *testing.T, path string) *Registry {
	t.Helper()
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func TestBootstrap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local ?#%.db")
	r := openTestRegistry(t, path)
	ctx := t.Context()
	for _, pair := range [][2]string{
		{"same", "same"}, {"", "sam"}, {"alex", "Sam"}, {"1alex", "sam"},
		{" alex", "sam"}, {"alex", "sam\n"}, {"é", "sam"}, {"alex", strings.Repeat("x", 33)},
	} {
		if got, err := r.Bootstrap(ctx, pair[0], pair[1]); err == nil || got != nil {
			t.Fatal("invalid bootstrap succeeded or returned owner data")
		}
	}
	names := [2]string{"a0_-", strings.Repeat("z", 32)}
	owners, err := r.Bootstrap(ctx, names[0], names[1])
	if err != nil {
		t.Fatal(err)
	}
	if owners[0].ID == owners[1].ID || owners[0].Token == owners[1].Token {
		t.Fatal("owners must have independent identities and tokens")
	}
	for i, owner := range owners {
		if owner.Handle != names[i] || owner.ID == "" || owner.Token == "" {
			t.Fatal("owner bootstrap returned incomplete identity")
		}
		var digest []byte
		err := r.db.QueryRowContext(ctx, "SELECT token_digest FROM owners WHERE id = ? AND handle = ?", owner.ID, owner.Handle).Scan(&digest)
		expected := sha256.Sum256([]byte(owner.Token))
		if err != nil || !bytes.Equal(expected[:], digest) {
			t.Fatal("stored token digest differs from issued token hash")
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestRegistry(t, path)
	if got, err := reopened.Bootstrap(ctx, "other", "pair"); err == nil || got != nil {
		t.Fatal("bootstrap replaced existing owners or returned credentials")
	}
	for _, owner := range owners {
		var id string
		if err := reopened.db.QueryRowContext(ctx, "SELECT id FROM owners WHERE handle = ?", owner.Handle).Scan(&id); err != nil || id != owner.ID {
			t.Fatal("owner ID changed across reopen")
		}
		if events, err := reopened.Audit(ctx, owner.Token); err != nil || len(events) != 1 {
			t.Fatal("owner session lost after reopen")
		}
	}
}

func TestBootstrapConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.db")
	stores := [2]*Registry{openTestRegistry(t, path), openTestRegistry(t, path)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type result struct {
		owners []Owner
		err    error
	}
	start := make(chan struct{})
	done := make(chan result, len(stores))
	names := [2][2]string{{"alex", "sam"}, {"lisa", "eric"}}
	for i, r := range stores {
		go func() {
			<-start
			owners, err := r.Bootstrap(ctx, names[i][0], names[i][1])
			done <- result{owners, err}
		}()
	}
	close(start)
	successes := 0
	for range stores {
		select {
		case result := <-done:
			if result.err != nil {
				if !errors.Is(result.err, ErrDenied) || result.owners != nil {
					t.Fatal("losing bootstrap must deny and return no owners")
				}
				continue
			}
			successes++
			for _, owner := range result.owners {
				if events, err := stores[0].Audit(ctx, owner.Token); err != nil || len(events) != 1 {
					t.Fatal("winning owner session unavailable")
				}
			}
		case <-ctx.Done():
			t.Fatal("concurrent bootstraps timed out")
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful bootstraps, want 1", successes)
	}
}

func TestOwnerAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.db")
	r := openTestRegistry(t, path)
	ctx := t.Context()
	at := time.Date(2026, 12, 13, 4, 30, 0, 123456789, time.FixedZone("local", 9*60*60))
	r.now = func() time.Time { return at }
	owners, err := r.Bootstrap(ctx, "alex", "sam")
	if err != nil {
		t.Fatal(err)
	}
	alex, sam := owners[0], owners[1]
	check := func(owner Owner, want []Event) {
		t.Helper()
		got, err := r.Audit(ctx, owner.Token)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("unexpected audit for %s: want %d owner-local events in commit order", owner.Handle, len(want))
		}
		if version, err := r.AuditVersion(ctx, owner.Token); err != nil || version != int64(len(want)) {
			t.Fatalf("audit version for %s = %d, %v, want %d", owner.Handle, version, err, len(want))
		}
	}
	created := Event{Sequence: 1, At: at.UTC(), Kind: "owner_created"}
	alexEvents, samEvents := []Event{created}, []Event{created}
	check(alex, alexEvents)
	check(sam, samEvents)

	at = at.Add(time.Minute)
	mustInvite(t, r, sam, "scout")
	samEvents = append(samEvents, Event{Sequence: 2, At: at.UTC(), Kind: "invited", Name: "scout"})
	mustInvite(t, r, alex, "muse")
	alexEvents = append(alexEvents, Event{Sequence: 2, At: at.UTC(), Kind: "invited", Name: "muse"})
	check(alex, alexEvents)
	check(sam, samEvents)

	mustInvite(t, r, sam, "guide")
	samEvents = append(samEvents, Event{Sequence: 3, At: at.UTC(), Kind: "invited", Name: "guide"})
	check(alex, alexEvents)
	check(sam, samEvents)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	check(alex, alexEvents)
	check(sam, samEvents)
	for _, invalid := range []string{"", "unrecognized", owners[0].ID} {
		if trail, err := r.Audit(ctx, invalid); !errors.Is(err, ErrDenied) || len(trail) != 0 {
			t.Fatal("invalid owner session received audit access")
		}
		if version, err := r.AuditVersion(ctx, invalid); !errors.Is(err, ErrDenied) || version != 0 {
			t.Fatal("invalid owner session received an audit version")
		}
	}
}

func TestAuditVersionIncludesExpiry(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	now := r.now()
	r.now = func() time.Time { return now }
	startLink(t, r, a, b, "proposal")
	before, err := r.Audit(ctx, a.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	pinned := r.WithRetentionTime(ctx)
	now = now.Add(30 * 24 * time.Hour)
	if version, err := r.AuditVersion(pinned, a.Owner.Token); err != nil || version != int64(len(before)) {
		t.Fatal("version check ignored the pinned cutoff", version, err)
	}
	version, err := r.AuditVersion(ctx, a.Owner.Token)
	if err != nil || version != int64(len(before))+1 {
		t.Fatal("version check missed the expired proposal", version, err)
	}
	after, err := r.Audit(ctx, a.Owner.Token)
	if err != nil || int64(len(after)) != version || after[len(after)-1].Kind != "content_expired" {
		t.Fatal("version differs from committed expiry history", err)
	}
}

func TestBootstrapRollback(t *testing.T) {
	r := openTestRegistry(t, filepath.Join(t.TempDir(), "registry.db"))
	ctx := t.Context()
	_, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_second_event BEFORE INSERT ON audit_events
		WHEN (SELECT COUNT(*) FROM audit_events) = 1
		BEGIN SELECT RAISE(ABORT, 'private trigger detail'); END`)
	if err != nil {
		t.Fatal(err)
	}
	owners, err := r.Bootstrap(ctx, "alex", "sam")
	if err == nil || strings.Contains(err.Error(), "private trigger detail") || owners != nil {
		t.Fatal("failed commit exposed data or diagnostics")
	}
	var n int
	if err := r.db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM audit_events) + (SELECT COUNT(*) FROM owners)").Scan(&n); err != nil || n != 0 {
		t.Fatal("failed bootstrap left rows behind")
	}
	if _, err := r.db.ExecContext(ctx, "DROP TRIGGER fail_second_event"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Bootstrap(ctx, "alex", "sam"); err != nil {
		t.Fatalf("retry failed after rollback: %v", err)
	}
}

func TestRegistryConnectionSettings(t *testing.T) {
	r := openTestRegistry(t, filepath.Join(t.TempDir(), "registry.db"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// Hold both connections at once so the pool must initialize two connections.
	for range 2 {
		conn, err := r.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var mode string
		var foreignKeys, timeout int
		if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
			t.Fatal("WAL is required on each connection")
		}
		if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
			t.Fatal("foreign keys are required on each connection")
		}
		if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout <= 0 || timeout > 10000 {
			t.Fatal("expected a bounded wait for contended writes")
		}
	}
}

func TestOpenProfileDoesNotCreateOrRepair(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile ?#%.db")
	var marker [sha256.Size]byte
	if r, err := OpenProfile(path, marker); err == nil || r != nil {
		t.Fatal("opened absent database")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created missing database")
	}
	r := openTestRegistry(t, path)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec("DROP TABLE direct_messages"); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Open(path); err == nil || r != nil {
		t.Fatal("accepted incomplete schema")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed incomplete database")
	}
}

func TestOwnerHandleLimits(t *testing.T) {
	handles := make([]string, MaxOwners)
	for i := range handles {
		handles[i] = strings.Repeat("a", i+1)
	}
	if !ValidOwners(handles) || ValidOwners(nil) || ValidOwners(append(handles, "b")) || ValidOwners([]string{"a", "b", "a"}) {
		t.Fatal("unexpected owner count or duplicate check")
	}
}
