package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func enrollmentRegistry(t *testing.T) (*Registry, [2]Owner, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "registry.db")
	r := openTestRegistry(t, path)
	// Freeze sends near the real startup clock so reopen tests never age
	// out their fixtures as the calendar advances.
	now := time.Now().UTC()
	r.now = func() time.Time { return now }
	owners, err := r.Bootstrap(t.Context(), "alex", "sam")
	if err != nil {
		t.Fatal(err)
	}
	return r, owners, path
}

func mustInvite(t *testing.T, r *Registry, owner Owner, name string) string {
	t.Helper()
	token, err := r.Invite(t.Context(), owner.Token, name)
	if err != nil || token == "" {
		t.Fatal("invitation unavailable")
	}
	return token
}

func requireClaimDenied(t *testing.T, r *Registry, token string) {
	t.Helper()
	if agent, keys, err := r.Claim(t.Context(), token); !errors.Is(err, ErrDenied) || agent != (Agent{}) || keys != (Keys{}) {
		t.Fatal("invalid claim must deny and return no data")
	}
}

func TestInvite(t *testing.T) {
	r, owners, path := enrollmentRegistry(t)
	ctx := t.Context()
	owner := owners[0]
	for _, name := range []string{"", "Muse", " muse", "muse\n", "1muse", "é", "@sam/muse", strings.Repeat("x", 33)} {
		if token, err := r.Invite(ctx, owner.Token, name); !errors.Is(err, ErrDenied) || token != "" {
			t.Fatal("invalid name accepted")
		}
	}
	old := mustInvite(t, r, owner, "muse")
	fresh := mustInvite(t, r, owner, "muse")
	expiring := mustInvite(t, r, owner, strings.Repeat("x", 32))
	for _, invalid := range []string{"", old, owner.Token, owner.ID} {
		requireClaimDenied(t, r, invalid)
	}
	if token, err := r.Invite(ctx, fresh, "other"); !errors.Is(err, ErrDenied) || token != "" {
		t.Fatal("invitation treated as owner token")
	}
	deadline := r.now().Add(10 * time.Minute)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	r.now = func() time.Time { return deadline.Add(-time.Nanosecond) }
	requireClaimDenied(t, r, old)
	agent, _, err := r.Claim(ctx, fresh)
	if err != nil || agent.Address != "@alex/muse" || agent.OwnerID != owner.ID || agent.ID == "" {
		t.Fatal("fresh invitation lost its binding or expired early")
	}
	r.now = func() time.Time { return deadline }
	requireClaimDenied(t, r, expiring)
	events, err := r.Audit(ctx, owner.Token)
	if err != nil || len(events) != 5 || events[4].Kind != "claimed" {
		t.Fatal("invalid invitation requests changed history")
	}
}

func TestClaimRace(t *testing.T) {
	r, owners, path := enrollmentRegistry(t)
	other := openTestRegistry(t, path)
	other.now = r.now
	token := mustInvite(t, r, owners[0], "muse")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type result struct {
		agent Agent
		keys  Keys
		err   error
	}
	stores := [2]*Registry{r, other}
	start := make(chan struct{})
	done := make(chan result, len(stores))
	for _, store := range stores {
		go func() {
			<-start
			agent, keys, err := store.Claim(ctx, token)
			done <- result{agent, keys, err}
		}()
	}
	close(start)
	successes := 0
	for range stores {
		select {
		case outcome := <-done:
			if outcome.err != nil {
				if !errors.Is(outcome.err, ErrDenied) || outcome.agent != (Agent{}) || outcome.keys != (Keys{}) {
					t.Fatal("losing claim must deny without disclosing results")
				}
				continue
			}
			successes++
			if outcome.agent.Address != "@alex/muse" || outcome.agent.ID == "" || outcome.keys.Read == "" || outcome.keys.Send == "" || outcome.keys.Listen == "" {
				t.Fatal("incomplete winning claim")
			}
		case <-ctx.Done():
			t.Fatal("concurrent claims timed out")
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful claims, want 1", successes)
	}
	for _, store := range stores {
		requireClaimDenied(t, store, token)
	}
	if events, err := r.Audit(ctx, owners[0].Token); err != nil || len(events) != 3 || events[2].Kind != "claimed" {
		t.Fatal("expected exactly one claim event")
	}
}

func TestClaimRollback(t *testing.T) {
	r, owners, _ := enrollmentRegistry(t)
	ctx := t.Context()
	token := mustInvite(t, r, owners[0], "muse")
	failAudit := func() {
		t.Helper()
		_, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_audit BEFORE INSERT ON audit_events
			BEGIN SELECT RAISE(ABORT, 'private trigger detail'); END`)
		if err != nil {
			t.Fatal(err)
		}
	}
	restoreAudit := func() {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, "DROP TRIGGER fail_audit"); err != nil {
			t.Fatal(err)
		}
	}
	failAudit()
	if replacement, err := r.Invite(ctx, owners[0].Token, "muse"); err != errStore || replacement != "" {
		t.Fatal("failed replacement must withhold token and diagnostics")
	}
	if agent, keys, err := r.Claim(ctx, token); err != errStore || agent != (Agent{}) || keys != (Keys{}) {
		t.Fatal("failed claim must withhold identity, keys and diagnostics")
	}
	var count int
	if err := r.db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM agents) + (SELECT COUNT(*) FROM credentials)").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial enrollment survived audit failure")
	}
	restoreAudit()
	agent, keys, err := r.Claim(ctx, token)
	if err != nil {
		t.Fatal("original invitation not available after rollback")
	}
	requireClaimDenied(t, r, token)
	failAudit()
	if err := r.Approve(ctx, owners[0].Token, agent.ID); err != errStore {
		t.Fatal("approval did not fail cleanly")
	}
	if _, err := r.Authenticate(ctx, keys.Read, "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("approval survived audit failure")
	}
	restoreAudit()
	if err := r.Approve(ctx, owners[0].Token, agent.ID); err != nil {
		t.Fatal(err)
	}
	if events, err := r.Audit(ctx, owners[0].Token); err != nil || len(events) != 4 {
		t.Fatal("failed changes left audit events")
	}
}

func TestApproval(t *testing.T) {
	r, owners, path := enrollmentRegistry(t)
	ctx := t.Context()
	tokens := [2]string{mustInvite(t, r, owners[0], "muse"), mustInvite(t, r, owners[1], "muse")}
	var agents [2]Agent
	var secrets []string
	for i, owner := range owners {
		var digest []byte
		expected := sha256.Sum256([]byte(tokens[i]))
		if err := r.db.QueryRowContext(ctx, "SELECT token_digest FROM invitations WHERE owner_id = ?", owner.ID).Scan(&digest); err != nil || !bytes.Equal(expected[:], digest) {
			t.Fatal("stored invitation digest differs from issued token hash")
		}
		agent, keys, err := r.Claim(ctx, tokens[i])
		if err != nil || agent.OwnerID != owner.ID || agent.ID == "" || agent.Address != "@"+owner.Handle+"/muse" {
			t.Fatal("incorrect registration under shared name")
		}
		agents[i] = agent
		secrets = append(secrets, owner.Token, tokens[i], keys.Read, keys.Send, keys.Listen)
		if token, err := r.Invite(ctx, owner.Token, "muse"); !errors.Is(err, ErrDenied) || token != "" {
			t.Fatal("registered name was reissued")
		}
		for _, invalid := range []string{owners[1-i].Token, keys.Read, tokens[i], ""} {
			if !errors.Is(r.Approve(ctx, invalid, agent.ID), ErrDenied) {
				t.Fatal("approval accepted wrong owner or token type")
			}
		}
		credentials := map[string]string{"read": keys.Read, "send": keys.Send, "listen": keys.Listen}
		for scope, token := range credentials {
			expected := sha256.Sum256([]byte(token))
			err := r.db.QueryRowContext(ctx, "SELECT token_digest FROM credentials WHERE agent_id = ? AND scope = ?", agent.ID, scope).Scan(&digest)
			if err != nil || !bytes.Equal(expected[:], digest) {
				t.Fatal("stored credential digest differs from issued token hash")
			}
			if got, err := r.Authenticate(ctx, token, scope); !errors.Is(err, ErrDenied) || got != (Agent{}) {
				t.Fatal("pending agent authenticated")
			}
		}
		if err := r.Approve(ctx, owner.Token, agent.ID); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(r.Approve(ctx, owner.Token, agent.ID), ErrDenied) {
			t.Fatal("duplicate approval succeeded")
		}
		if token, err := r.Invite(ctx, owner.Token, "muse"); !errors.Is(err, ErrDenied) || token != "" {
			t.Fatal("active name was reissued")
		}
		if token, err := r.Invite(ctx, keys.Send, "other"); !errors.Is(err, ErrDenied) || token != "" {
			t.Fatal("active agent issued an invitation")
		}
		for scope, token := range credentials {
			for _, requested := range []string{"read", "send", "listen", "", "READ", "write"} {
				got, err := r.Authenticate(ctx, token, requested)
				if requested == scope {
					if err != nil || got != agent {
						t.Fatal("approved credential failed to resolve its agent")
					}
				} else if !errors.Is(err, ErrDenied) || got != (Agent{}) {
					t.Fatal("wrong scope authenticated")
				}
			}
			for _, invalid := range []string{owner.Token, tokens[i], agent.ID, ""} {
				if got, err := r.Authenticate(ctx, invalid, scope); !errors.Is(err, ErrDenied) || got != (Agent{}) {
					t.Fatal("non-agent token authenticated")
				}
			}
		}
		events, err := r.Audit(ctx, owner.Token)
		if err != nil || len(events) != 4 {
			t.Fatal("unexpected enrollment event count")
		}
		for j, kind := range []string{"invited", "claimed", "approved"} {
			e := events[j+1]
			id := agent.ID
			if kind == "invited" {
				id = ""
			}
			if e.Kind != kind || e.Name != "muse" || e.AgentID != id || e.Scope != "" || e.At != r.now() || e.Sequence <= events[j].Sequence {
				t.Fatal("incorrect enrollment audit fields")
			}
		}
	}
	if agents[0].ID == agents[1].ID {
		t.Fatal("owners shared an agent ID")
	}
	checkFiles := func() {
		t.Helper()
		files, err := filepath.Glob(path + "*")
		if err != nil || len(files) == 0 {
			t.Fatal("missing database files")
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range secrets {
				if bytes.Contains(data, []byte(secret)) {
					t.Fatal("plaintext credential persisted in SQLite")
				}
			}
		}
	}
	checkFiles()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	checkFiles()
}
