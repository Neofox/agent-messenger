package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

type enrollment struct {
	Owner      Owner
	Invitation string
	Agent      Agent
	Keys       Keys
}

func enrollMuse(t *testing.T, r *Registry, owner Owner, approve bool) enrollment {
	t.Helper()
	token := mustInvite(t, r, owner, "muse")
	agent, keys, err := r.Claim(t.Context(), token)
	if err != nil {
		t.Fatal("claim failed")
	}
	if approve && r.Approve(t.Context(), owner.Token, agent.ID) != nil {
		t.Fatal("approval failed")
	}
	return enrollment{owner, token, agent, keys}
}

func (e enrollment) credentials() map[string]string {
	return map[string]string{"read": e.Keys.Read, "send": e.Keys.Send, "listen": e.Keys.Listen}
}

func checkAccess(t *testing.T, r *Registry, token, scope string, want Agent) {
	t.Helper()
	got, err := r.Authenticate(t.Context(), token, scope)
	if want == (Agent{}) {
		if err != ErrDenied || got != (Agent{}) {
			t.Fatal("invalid credential did not yield a clean denial")
		}
	} else if err != nil || got != want {
		t.Fatal("live credential did not resolve to its original identity")
	}
}

func requireChangeDenied(t *testing.T, r *Registry, token, id, scope string) {
	t.Helper()
	if key, err := r.Rotate(t.Context(), token, id, scope); err != ErrDenied || key != "" {
		t.Fatal("invalid rotation was not denied cleanly")
	}
	if r.Revoke(t.Context(), token, id, scope) != ErrDenied {
		t.Fatal("invalid revocation was not denied cleanly")
	}
}

func TestKeyLifecycle(t *testing.T) {
	for _, scope := range []string{"read", "send", "listen"} {
		t.Run(scope, func(t *testing.T) {
			ctx := t.Context()
			r, owners, _ := enrollmentRegistry(t)
			e := enrollMuse(t, r, owners[0], false)
			token, id := e.Owner.Token, e.Agent.ID
			requireChangeDenied(t, r, token, id, scope)
			if err := r.Approve(ctx, token, id); err != nil {
				t.Fatal("approval failed")
			}
			for _, invalid := range []string{"", "READ", "listen ", "owner"} {
				requireChangeDenied(t, r, token, id, invalid)
			}
			for _, invalid := range []string{owners[1].Token, e.Keys.Read, e.Invitation, ""} {
				requireChangeDenied(t, r, invalid, id, scope)
			}
			requireChangeDenied(t, r, token, e.Owner.ID, scope)
			original := e.credentials()[scope]
			checkAccess(t, r, original, scope, e.Agent)
			rotated, err := r.Rotate(ctx, token, id, scope)
			if err != nil || rotated == "" {
				t.Fatal("rotation failed")
			}
			expected := sha256.Sum256([]byte(rotated))
			var digest []byte
			err = r.db.QueryRowContext(ctx, "SELECT token_digest FROM credentials WHERE agent_id = ? AND scope = ?", id, scope).Scan(&digest)
			if err != nil || !bytes.Equal(digest, expected[:]) {
				t.Fatal("rotated key digest mismatch")
			}
			checkAccess(t, r, original, scope, Agent{})
			checkAccess(t, r, rotated, scope, e.Agent)
			for other, key := range e.credentials() {
				if other != scope {
					checkAccess(t, r, key, other, e.Agent)
					checkAccess(t, r, rotated, other, Agent{})
				}
			}
			if r.Revoke(ctx, token, id, scope) != nil || r.Revoke(ctx, token, id, scope) != ErrDenied {
				t.Fatal("expected one successful revocation")
			}
			checkAccess(t, r, rotated, scope, Agent{})
			for other, key := range e.credentials() {
				if other != scope {
					checkAccess(t, r, key, other, e.Agent)
				}
			}
			fresh, err := r.Rotate(ctx, token, id, scope)
			if err != nil || fresh == "" {
				t.Fatal("could not reissue revoked scope")
			}
			checkAccess(t, r, fresh, scope, e.Agent)
			checkAccess(t, r, rotated, scope, Agent{})
			checkAccess(t, r, original, scope, Agent{})
			events, err := r.Audit(ctx, token)
			if err != nil || len(events) != 7 {
				t.Fatal("expected exactly three key events")
			}
			for i, kind := range []string{"rotated", "revoked", "rotated"} {
				event := events[4+i]
				if event.Kind != kind || event.Name != "muse" || event.AgentID != id || event.Scope != scope || event.At != r.now() || event.Sequence <= events[3+i].Sequence {
					t.Fatal("unexpected key event")
				}
			}
			if events, err := r.Audit(ctx, owners[1].Token); err != nil || len(events) != 1 {
				t.Fatal("denial changed other owner's history")
			}
		})
	}
}

func checkDisabled(t *testing.T, r *Registry, e enrollment) {
	t.Helper()
	ctx := t.Context()
	token, id := e.Owner.Token, e.Agent.ID
	if r.Disable(ctx, token, id) != ErrDenied || r.Approve(ctx, token, id) != ErrDenied {
		t.Fatal("disabled agent allowed a state transition")
	}
	for scope, key := range e.credentials() {
		checkAccess(t, r, key, scope, Agent{})
		requireChangeDenied(t, r, token, id, scope)
	}
	if invitation, err := r.Invite(ctx, token, "muse"); err != ErrDenied || invitation != "" {
		t.Fatal("disabled address became available")
	}
}

func TestDisable(t *testing.T) {
	for _, active := range []bool{false, true} {
		r, owners, _ := enrollmentRegistry(t)
		e := enrollMuse(t, r, owners[0], active)
		for _, invalid := range []string{owners[1].Token, e.Keys.Send, ""} {
			if r.Disable(t.Context(), invalid, e.Agent.ID) != ErrDenied {
				t.Fatal("unauthorized disablement")
			}
		}
		if err := r.Disable(t.Context(), e.Owner.Token, e.Agent.ID); err != nil {
			t.Fatal("disable failed")
		}
		checkDisabled(t, r, e)
		want := 4
		if active {
			want++
		}
		events, err := r.Audit(t.Context(), e.Owner.Token)
		if err != nil || len(events) != want {
			t.Fatal("unexpected disable event count")
		}
		last := events[want-1]
		if last.Kind != "disabled" || last.Name != "muse" || last.AgentID != e.Agent.ID || last.Scope != "" {
			t.Fatal("unexpected disable event fields")
		}
	}
}

func TestRotateRollback(t *testing.T) {
	r, owners, _ := enrollmentRegistry(t)
	ctx := t.Context()
	e := enrollMuse(t, r, owners[0], true)
	token, id := e.Owner.Token, e.Agent.ID
	if _, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_audit BEFORE INSERT ON audit_events
		BEGIN SELECT RAISE(ABORT, 'private trigger detail'); END`); err != nil {
		t.Fatal("could not install audit failure")
	}
	if key, err := r.Rotate(ctx, token, id, "read"); err != errStore || key != "" {
		t.Fatal("failed rotation disclosed data")
	}
	if r.Revoke(ctx, token, id, "send") != errStore || r.Disable(ctx, token, id) != errStore {
		t.Fatal("audit failures were not reported cleanly")
	}
	for scope, key := range e.credentials() {
		checkAccess(t, r, key, scope, e.Agent)
	}
	if events, err := r.Audit(ctx, token); err != nil || len(events) != 4 {
		t.Fatal("failed mutations changed history")
	}
}

type restartFixture struct {
	Path           string
	At             time.Time
	Live, Disabled enrollment
	Rotated        string
}

func (f restartFixture) checkRedacted(t *testing.T, data []byte) {
	t.Helper()
	for _, e := range []enrollment{f.Live, f.Disabled} {
		for _, secret := range []string{e.Owner.Token, e.Invitation, e.Keys.Read, e.Keys.Send, e.Keys.Listen, f.Rotated} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatal("plaintext secret in database or subprocess diagnostics")
			}
		}
	}
}

func TestFreshProcess(t *testing.T) {
	const checked = "reopened registry verified"
	if os.Getenv("IDENTITY_TEST_REOPEN") == "1" {
		var f restartFixture
		if json.NewDecoder(os.Stdin).Decode(&f) != nil {
			t.Fatal("missing restart fixture")
		}
		checkReopened(t, f)
		fmt.Println(checked)
		return
	}

	r, owners, path := enrollmentRegistry(t)
	f := restartFixture{Path: path, At: r.now()}
	f.Live = enrollMuse(t, r, owners[0], true)
	f.Disabled = enrollMuse(t, r, owners[1], true)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var err error
	f.Rotated, err = r.Rotate(ctx, f.Live.Owner.Token, f.Live.Agent.ID, "read")
	if err != nil || f.Rotated == "" || r.Revoke(ctx, f.Live.Owner.Token, f.Live.Agent.ID, "send") != nil ||
		r.Disable(ctx, f.Disabled.Owner.Token, f.Disabled.Agent.ID) != nil || r.Close() != nil {
		t.Fatal("could not prepare closed registry")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal("test binary unavailable")
	}
	var stdin bytes.Buffer
	if json.NewEncoder(&stdin).Encode(f) != nil {
		t.Fatal("could not encode restart fixture")
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFreshProcess$")
	cmd.Env = []string{"IDENTITY_TEST_REOPEN=1"}
	cmd.Stdin = &stdin
	// Capture diagnostics privately. Never echo potential secrets from a broken child.
	output, err := cmd.CombinedOutput()
	f.checkRedacted(t, output)
	if err != nil || !bytes.Contains(output, []byte(checked)) {
		t.Fatal("fresh-process registry checks failed")
	}
}

func checkReopened(t *testing.T, f restartFixture) {
	t.Helper()
	r := openTestRegistry(t, f.Path)
	r.now = func() time.Time { return f.At } // Replays must fail before the original deadline.
	for _, e := range []enrollment{f.Live, f.Disabled} {
		requireClaimDenied(t, r, e.Invitation)
	}
	checkAccess(t, r, f.Live.Keys.Read, "read", Agent{})
	checkAccess(t, r, f.Live.Keys.Send, "send", Agent{})
	checkAccess(t, r, f.Live.Keys.Listen, "listen", f.Live.Agent)
	checkAccess(t, r, f.Rotated, "read", f.Live.Agent)
	checkDisabled(t, r, f.Disabled)

	data, err := os.ReadFile(f.Path)
	if err != nil || len(data) == 0 {
		t.Fatal("database missing")
	}
	f.checkRedacted(t, data)
	for i, e := range []enrollment{f.Live, f.Disabled} {
		status := "active"
		if i == 1 {
			status = "disabled"
		}
		var id string
		err := r.db.QueryRowContext(t.Context(), "SELECT id FROM agents WHERE owner_id = ? AND name = 'muse' AND status = ?", e.Owner.ID, status).Scan(&id)
		if err != nil || id != e.Agent.ID {
			t.Fatal("agent status or identity changed")
		}
		// Exact field matches exclude secrets, digests and the other owner's events.
		first := int64(3 + 3*i)
		want := []Event{
			{Sequence: int64(i + 1), At: f.At, Kind: "owner_created"},
			{Sequence: first, At: f.At, Kind: "invited", Name: "muse"},
			{Sequence: first + 1, At: f.At, Kind: "claimed", Name: "muse", AgentID: id},
			{Sequence: first + 2, At: f.At, Kind: "approved", Name: "muse", AgentID: id},
		}
		if i == 0 {
			want = append(want, Event{Sequence: 9, At: f.At, Kind: "rotated", Name: "muse", AgentID: id, Scope: "read"},
				Event{Sequence: 10, At: f.At, Kind: "revoked", Name: "muse", AgentID: id, Scope: "send"})
		} else {
			want = append(want, Event{Sequence: 11, At: f.At, Kind: "disabled", Name: "muse", AgentID: id})
		}
		got, err := r.Audit(t.Context(), e.Owner.Token)
		if err != nil || len(got) != len(want) {
			t.Fatal("owner history missing or contaminated")
		}
		for j := range got {
			if got[j] != want[j] {
				t.Fatal("reopened event incorrect or unredacted")
			}
		}
	}
}
