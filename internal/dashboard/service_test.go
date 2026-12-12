package dashboard

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
	"time"

	"agent-messenger/internal/identity"
)

func demoService(t *testing.T) (*Service, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "registry.db")
	r, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	s, err := NewService(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func readOwner(t *testing.T, s *Service, owner string) Snapshot {
	t.Helper()
	snap, err := s.Snapshot(t.Context(), owner)
	if err != nil || snap.Owner != owner || len(snap.Events) == 0 || snap.Version != int64(len(snap.Events)) {
		t.Fatalf("missing or inconsistent snapshot for %s", owner)
	}
	for i, event := range snap.Events {
		if event.Sequence != int64(i+1) || event.At.IsZero() || event.At.Location() != time.UTC {
			t.Fatal("invalid private event sequence or timestamp")
		}
	}
	return snap
}

func findAgent(t *testing.T, snap Snapshot, name string) Agent {
	t.Helper()
	for _, agent := range snap.Agents {
		if agent.Name == name {
			return agent
		}
	}
	t.Fatalf("missing %s", name)
	return Agent{}
}

func TestDemoOwners(t *testing.T) {
	s, _ := demoService(t)
	ctx := t.Context()
	if _, err := s.Snapshot(ctx, "other"); err != ErrUnknownOwner {
		t.Fatal("unknown owner accepted")
	}
	if _, err := s.Apply(ctx, "other", Action{Version: 1, Kind: "invite", Name: "muse"}); err != ErrUnknownOwner {
		t.Fatal("unknown owner could apply actions")
	}
	ids := map[string]bool{}
	for owner, roster := range map[string]map[string]string{
		"alex": {"muse": "active", "codex": "active", "gemini": "active", "deepseek": "pending", "scout": "disabled"},
		"sam":  {"muse": "active"},
	} {
		snap := readOwner(t, s, owner)
		if len(snap.Agents) != len(roster) {
			t.Fatal("unexpected demo roster")
		}
		for name, status := range roster {
			a := findAgent(t, snap, name)
			active := status == "active"
			if a.ID == "" || ids[a.ID] || a.Address != "@"+owner+"/"+name || a.Status != status ||
				a.Read != active || a.Send != active || a.Listen != active {
				t.Fatalf("wrong identity or effective grants for %s/%s", owner, name)
			}
			ids[a.ID] = true
		}
		for _, event := range snap.Events {
			if event.Name == "" && event.Kind == "owner_created" {
				continue
			}
			if agent := findAgent(t, snap, event.Name); event.Kind != "invited" && event.AgentID != agent.ID {
				t.Fatal("event belongs to another identity")
			}
		}
		checkSnapshotJSON(t, snap)
	}
}

func checkSnapshotJSON(t *testing.T, snap Snapshot) {
	t.Helper()
	b, err := json.Marshal(snap)
	// The registry uses 32 random bytes for secrets and SHA-256 digests.
	if err != nil || regexp.MustCompile(`[A-Za-z0-9_+/-]{43}`).Match(b) {
		t.Fatal("invalid snapshot or possible secret material")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil || len(fields) != 4 || fields["owner"] == nil || fields["version"] == nil {
		t.Fatal("unexpected snapshot fields")
	}
	for key, names := range map[string][]string{
		"agents": {"id", "name", "address", "status", "read", "send", "listen"},
		"events": {"sequence", "at", "kind", "agentId", "name", "scope"},
	} {
		var rows []map[string]json.RawMessage
		if json.Unmarshal(fields[key], &rows) != nil || len(rows) == 0 {
			t.Fatalf("missing %s array", key)
		}
		for _, row := range rows {
			if len(row) != len(names) {
				t.Fatalf("unexpected %s fields", key)
			}
			for _, name := range names {
				if row[name] == nil {
					t.Fatalf("missing %s field", name)
				}
			}
		}
	}
}

func TestDashboardActions(t *testing.T) {
	s, _ := demoService(t)
	ctx := t.Context()
	sam := readOwner(t, s, "sam")
	alex := readOwner(t, s, "alex")
	reject := func(action Action, want error) {
		t.Helper()
		action.Version = alex.Version
		got, err := s.Apply(ctx, "alex", action)
		if err != want || !reflect.DeepEqual(got, Snapshot{}) || !reflect.DeepEqual(alex, readOwner(t, s, "alex")) {
			t.Fatalf("bad %s did not fail cleanly", action.Kind)
		}
	}
	for _, action := range []Action{
		{Kind: "invite", Name: "Wrong"}, {Kind: "invite", Name: "scout"}, {Kind: "invite", Name: "muse"},
		{Kind: "disable", AgentID: sam.Agents[0].ID},
	} {
		reject(action, identity.ErrDenied)
	}
	for _, action := range []Action{
		{Kind: "claim"}, {Kind: "invite"}, {Kind: "approve"}, {Kind: "disable", Name: "muse"},
		{Kind: "invite", Name: "test", AgentID: "other"}, {Kind: "rotate", AgentID: "id", Scope: "all"},
		{Kind: "revoke", AgentID: "id"}, {Kind: "approve", AgentID: "id", Scope: "send"},
	} {
		reject(action, ErrInvalidAction)
	}
	if _, err := s.Apply(ctx, "alex", Action{Kind: "invite", Name: "missing"}); err != ErrInvalidAction {
		t.Fatal("missing version accepted")
	}
	apply := func(action Action, kind string, count int64) Agent {
		t.Helper()
		action.Version = alex.Version
		got, err := s.Apply(ctx, "alex", action)
		if err != nil || got.Version != alex.Version+count || !reflect.DeepEqual(got, readOwner(t, s, "alex")) {
			t.Fatalf("wrong readback after %s", action.Kind)
		}
		alex = got
		a := findAgent(t, got, "helper")
		last := got.Events[len(got.Events)-1]
		if last.Kind != kind || last.Scope != action.Scope || last.Name != a.Name || last.AgentID != a.ID {
			t.Fatalf("incorrect event for %s", action.Kind)
		}
		return a
	}
	a := apply(Action{Kind: "invite", Name: "helper"}, "claimed", 2)
	invite := alex.Events[len(alex.Events)-2]
	if invite.Kind != "invited" || invite.Name != a.Name || a.Status != "pending" || a.Read || a.Send || a.Listen {
		t.Fatal("simulated claim must await explicit approval")
	}
	reject(Action{Kind: "invite", Name: a.Name}, identity.ErrDenied)
	reject(Action{Kind: "rotate", AgentID: a.ID, Scope: "send"}, identity.ErrDenied)
	id := a.ID
	a = apply(Action{Kind: "approve", AgentID: id}, "approved", 1)
	if a.Status != "active" || !a.Read || !a.Send || !a.Listen {
		t.Fatal("approval did not enable all scopes")
	}
	a = apply(Action{Kind: "revoke", AgentID: id, Scope: "listen"}, "revoked", 1)
	if !a.Read || !a.Send || a.Listen {
		t.Fatal("revocation changed the wrong scopes")
	}
	for range 2 {
		a = apply(Action{Kind: "rotate", AgentID: id, Scope: "listen"}, "rotated", 1)
		if !a.Read || !a.Send || !a.Listen {
			t.Fatal("rotation did not issue a new key")
		}
	}
	a = apply(Action{Kind: "disable", AgentID: id}, "disabled", 1)
	if a.ID != id || a.Status != "disabled" || a.Read || a.Send || a.Listen {
		t.Fatal("disablement must preserve identity and remove access")
	}
	reject(Action{Kind: "approve", AgentID: id}, identity.ErrDenied)
	checkSnapshotJSON(t, alex)
	if !reflect.DeepEqual(sam, readOwner(t, s, "sam")) {
		t.Fatal("Alex's actions changed Sam's data")
	}
}

func TestFailedClaimCanBeReissued(t *testing.T) {
	s, path := demoService(t)
	ctx := t.Context()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_claim BEFORE INSERT ON agents
		BEGIN SELECT RAISE(ABORT, 'private failure'); END`); err != nil {
		t.Fatal("could not inject claim failure")
	}
	before := readOwner(t, s, "sam")
	action := Action{Kind: "invite", Name: "retry", Version: before.Version}
	if got, err := s.Apply(ctx, "sam", action); err == nil || !reflect.DeepEqual(got, Snapshot{}) {
		t.Fatal("failed claim returned success or data")
	}
	after := readOwner(t, s, "sam")
	if after.Version != before.Version+1 || !reflect.DeepEqual(before.Agents, after.Agents) {
		t.Fatal("failed claim must commit only the invitation")
	}
	if _, err := db.ExecContext(ctx, "DROP TRIGGER fail_claim"); err != nil {
		t.Fatal("could not remove claim failure")
	}
	if _, err := s.Apply(ctx, "sam", action); err != ErrStale {
		t.Fatal("failed claim must invalidate stale decisions")
	}
	action.Version = after.Version
	if got, err := s.Apply(ctx, "sam", action); err != nil || findAgent(t, got, "retry").Status != "pending" {
		t.Fatal("could not reissue an unclaimed invitation")
	}
}

func TestStaleDecision(t *testing.T) {
	s, _ := demoService(t)
	ctx := t.Context()
	before := readOwner(t, s, "alex")
	id := findAgent(t, before, "deepseek").ID
	type result struct {
		snapshot Snapshot
		err      error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, kind := range []string{"approve", "disable"} {
		go func() {
			<-start
			snap, err := s.Apply(ctx, "alex", Action{Version: before.Version, Kind: kind, AgentID: id})
			results <- result{snap, err}
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || loser.err != ErrStale || !reflect.DeepEqual(loser.snapshot, Snapshot{}) ||
		winner.snapshot.Version != before.Version+1 || !reflect.DeepEqual(winner.snapshot, readOwner(t, s, "alex")) {
		t.Fatal("expected exactly one committed decision and one stale rejection")
	}
}
