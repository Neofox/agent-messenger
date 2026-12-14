package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-messenger/internal/identity"
)

// Unit tests exercise the service directly. HTTP calls bind the owner session
// under the same lock before reading a snapshot or applying a decision.
func (s *Service) Snapshot(ctx context.Context, owner string) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(ctx, owner)
}

func (s *Service) Apply(ctx context.Context, owner string, action Action) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applyLocked(ctx, owner, action)
}

func testRegistry(t *testing.T) (*identity.Registry, string) {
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
	return r, path
}

func demoService(t *testing.T) (*Service, string) {
	t.Helper()
	r, path := testRegistry(t)
	s, err := newDemoService(t.Context(), r)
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
		"jerome": {"muse": "active", "codex": "active", "gemini": "active", "deepseek": "pending", "scout": "disabled"},
		"sean":   {"muse": "active"},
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
		checkSnapshotJSON(t, s, snap)
	}
}

func checkSnapshotJSON(t *testing.T, s *Service, snap Snapshot) {
	t.Helper()
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal("invalid snapshot")
	}
	// Check the full payload against real demo credentials. Valid note and
	// message text can look like a digest, so scan only metadata by shape.
	s.mu.Lock()
	defer s.mu.Unlock()
	payload := string(b)
	for owner, token := range s.tokens {
		key := s.muses[owner].sendKey
		if strings.Contains(payload, token) || (key != "" && strings.Contains(payload, key)) {
			t.Fatal("demo credential in snapshot")
		}
	}
	snap.Thread.Note = ""
	snap.Thread.Messages = slices.Clone(snap.Thread.Messages)
	for i := range snap.Thread.Messages {
		snap.Thread.Messages[i].Body = ""
	}
	metadata, err := json.Marshal(snap)
	if err != nil || regexp.MustCompile(`[A-Za-z0-9_+/-]{43}`).Match(metadata) {
		t.Fatal("invalid snapshot or possible secret material")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil || len(fields) != 5 || fields["owner"] == nil || fields["version"] == nil {
		t.Fatal("unexpected snapshot fields")
	}
	var thread map[string]json.RawMessage
	if json.Unmarshal(fields["thread"], &thread) != nil || len(thread) != 6 || thread["ownerUnread"] == nil || thread["agentUnread"] == nil ||
		thread["id"] == nil || thread["state"] == nil || thread["note"] == nil || thread["messages"] == nil || string(thread["messages"]) == "null" {
		t.Fatal("missing thread fields or possible credential exposure")
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(thread["messages"], &messages) != nil {
		t.Fatal("invalid messages")
	}
	for _, m := range messages {
		if len(m) != 5 || m["id"] == nil || m["from"] == nil || m["body"] == nil || m["at"] == nil || m["replyTo"] == nil {
			t.Fatal("unexpected message fields")
		}
	}
	agentFields := []string{"id", "name", "address", "status", "read", "send", "listen"}
	if s.persistent {
		agentFields = append(agentFields, "project", "projectPaused")
	}
	for key, names := range map[string][]string{
		"agents": agentFields,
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
	sean := readOwner(t, s, "sean")
	jerome := readOwner(t, s, "jerome")
	reject := func(action Action, want error) {
		t.Helper()
		action.Version = jerome.Version
		got, err := s.Apply(ctx, "jerome", action)
		if err != want || !reflect.DeepEqual(got, Snapshot{}) || !reflect.DeepEqual(jerome, readOwner(t, s, "jerome")) {
			t.Fatalf("bad %s did not fail cleanly", action.Kind)
		}
	}
	for _, action := range []Action{
		{Kind: "invite", Name: "Wrong"}, {Kind: "invite", Name: "scout"}, {Kind: "invite", Name: "muse"},
		{Kind: "disable", AgentID: sean.Agents[0].ID},
	} {
		reject(action, identity.ErrDenied)
	}
	for _, action := range []Action{
		{Kind: "approve", AgentID: findAgent(t, jerome, "deepseek").ID, Project: "kite"},
		{Kind: "claim"}, {Kind: "invite"}, {Kind: "approve"}, {Kind: "disable", Name: "muse"},
		{Kind: "invite", Name: "test", AgentID: "other"}, {Kind: "rotate", AgentID: "id", Scope: "all"},
		{Kind: "revoke", AgentID: "id"}, {Kind: "approve", AgentID: "id", Scope: "send"},
	} {
		reject(action, ErrInvalidAction)
	}
	if _, err := s.Apply(ctx, "jerome", Action{Kind: "invite", Name: "missing"}); err != ErrInvalidAction {
		t.Fatal("missing version accepted")
	}
	apply := func(action Action, kind string, count int64) Agent {
		t.Helper()
		action.Version = jerome.Version
		got, err := s.Apply(ctx, "jerome", action)
		if err != nil || got.Version != jerome.Version+count || !reflect.DeepEqual(got, readOwner(t, s, "jerome")) {
			t.Fatalf("wrong readback after %s", action.Kind)
		}
		jerome = got
		a := findAgent(t, got, "helper")
		last := got.Events[len(got.Events)-1]
		if last.Kind != kind || last.Scope != action.Scope || last.Name != a.Name || last.AgentID != a.ID {
			t.Fatalf("incorrect event for %s", action.Kind)
		}
		return a
	}
	a := apply(Action{Kind: "invite", Name: "helper"}, "claimed", 2)
	invite := jerome.Events[len(jerome.Events)-2]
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
	checkSnapshotJSON(t, s, jerome)
	if !reflect.DeepEqual(sean, readOwner(t, s, "sean")) {
		t.Fatal("Jerome's actions changed Sean's data")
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
	before := readOwner(t, s, "sean")
	action := Action{Kind: "invite", Name: "retry", Version: before.Version}
	if got, err := s.Apply(ctx, "sean", action); err == nil || !reflect.DeepEqual(got, Snapshot{}) {
		t.Fatal("failed claim returned success or data")
	}
	after := readOwner(t, s, "sean")
	if after.Version != before.Version+1 || !reflect.DeepEqual(before.Agents, after.Agents) {
		t.Fatal("failed claim must commit only the invitation")
	}
	if _, err := db.ExecContext(ctx, "DROP TRIGGER fail_claim"); err != nil {
		t.Fatal("could not remove claim failure")
	}
	if _, err := s.Apply(ctx, "sean", action); err != ErrStale {
		t.Fatal("failed claim must invalidate stale decisions")
	}
	action.Version = after.Version
	if got, err := s.Apply(ctx, "sean", action); err != nil || findAgent(t, got, "retry").Status != "pending" {
		t.Fatal("could not reissue an unclaimed invitation")
	}
}

func TestStaleDecision(t *testing.T) {
	s, _ := demoService(t)
	ctx := t.Context()
	before := readOwner(t, s, "jerome")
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
			snap, err := s.Apply(ctx, "jerome", Action{Version: before.Version, Kind: kind, AgentID: id})
			results <- result{snap, err}
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || loser.err != ErrStale || !reflect.DeepEqual(loser.snapshot, Snapshot{}) ||
		winner.snapshot.Version != before.Version+1 || !reflect.DeepEqual(winner.snapshot, readOwner(t, s, "jerome")) {
		t.Fatal("expected exactly one committed decision and one stale rejection")
	}
}

func applyOwner(t *testing.T, s *Service, owner string, action Action, want error) Snapshot {
	t.Helper()
	before := readOwner(t, s, owner)
	action.Version = before.Version
	got, err := s.Apply(t.Context(), owner, action)
	if err != want {
		t.Fatalf("%s: got %v, want %v", action.Kind, err, want)
	}
	if want != nil && (!reflect.DeepEqual(got, Snapshot{}) || !reflect.DeepEqual(before, readOwner(t, s, owner))) {
		t.Fatal("failed action exposed or changed state")
	}
	return got
}

func TestLongNoteSnapshot(t *testing.T) {
	s, _ := demoService(t)
	note := strings.Repeat("x", 512)
	pending := applyOwner(t, s, "jerome", Action{Kind: "request", AgentID: s.muses["jerome"].id, Key: noteKey, Body: note}, nil)
	checkSnapshotJSON(t, s, pending)
	active := applyOwner(t, s, "sean", Action{Kind: "accept", ThreadID: pending.Thread.ID}, nil)
	checkSnapshotJSON(t, s, active)
	if pending.Thread.Note != note || len(active.Thread.Messages) != 1 || active.Thread.Messages[0].Body != note {
		t.Fatal("long note changed during pairing")
	}
}

func TestMuseCredentials(t *testing.T) {
	s, _ := demoService(t)
	sean := findAgent(t, readOwner(t, s, "sean"), "muse").ID
	jerome := findAgent(t, readOwner(t, s, "jerome"), "muse").ID
	rotate := Action{Kind: "rotate", AgentID: sean, Scope: "send"}
	applyOwner(t, s, "sean", rotate, nil)
	applyOwner(t, s, "sean", Action{Kind: "rotate", AgentID: jerome, Scope: "send"}, identity.ErrDenied)
	ask := Action{Kind: "request", AgentID: sean, Key: noteKey, Body: "private-note"}
	thread := applyOwner(t, s, "sean", ask, nil).Thread.ID
	revoke := Action{Kind: "revoke", AgentID: sean, Scope: "send"}
	applyOwner(t, s, "sean", revoke, nil)
	if s.muses["sean"].sendKey != "" {
		t.Fatal("revoked key retained")
	}
	applyOwner(t, s, "sean", ask, identity.ErrDenied)
	applyOwner(t, s, "sean", rotate, nil)
	applyOwner(t, s, "jerome", Action{Kind: "accept", ThreadID: thread}, identity.ErrDenied)
	ask.Key = replyKey
	thread = applyOwner(t, s, "sean", ask, nil).Thread.ID
	applyOwner(t, s, "jerome", Action{Kind: "revoke", AgentID: jerome, Scope: "read"}, nil)
	applyOwner(t, s, "jerome", Action{Kind: "accept", ThreadID: thread}, nil)
	send := Action{Kind: "send", ThreadID: thread, Key: "aad1030f-cb0c-4720-8c47-a2f8ad4bfbed", Body: "second"}
	applyOwner(t, s, "sean", revoke, nil)
	applyOwner(t, s, "sean", send, identity.ErrDenied)
	applyOwner(t, s, "sean", rotate, nil)
	applyOwner(t, s, "sean", send, nil)
	if len(readOwner(t, s, "jerome").Thread.Messages) != 2 {
		t.Fatal("agent read grant affected owner access")
	}
	applyOwner(t, s, "sean", Action{Kind: "disable", AgentID: sean}, nil)
	if s.muses["sean"].sendKey != "" || readOwner(t, s, "jerome").Thread.State != "unavailable" {
		t.Fatal("disable failed to clear credential or close conversation")
	}
}

func TestCompetingPairDecisions(t *testing.T) {
	s, _ := demoService(t)
	jerome := findAgent(t, readOwner(t, s, "jerome"), "muse").ID
	thread := applyOwner(t, s, "jerome", Action{Kind: "request", AgentID: jerome, Key: noteKey, Body: "private-note"}, nil).Thread.ID
	sean := readOwner(t, s, "sean")
	type result struct {
		kind string
		err  error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, kind := range []string{"accept", "decline"} {
		go func() {
			<-start
			_, err := s.Apply(t.Context(), "sean", Action{Kind: kind, Version: sean.Version, ThreadID: thread})
			results <- result{kind, err}
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	after := readOwner(t, s, "sean")
	sender := readOwner(t, s, "jerome").Thread
	wantSender := after.Thread
	wantSender.OwnerUnread = 0
	if winner.err != nil || loser.err != ErrStale || after.Version != sean.Version+1 || !reflect.DeepEqual(wantSender, sender) {
		t.Fatal("expected one committed decision and one stale conflict")
	}
	if winner.kind == "accept" {
		checkThreadCounts(t, after.Thread, 1, 0)
		if after.Thread.State != "active" || len(after.Thread.Messages) != 1 {
			t.Fatal("wrong release count")
		}
	} else if after.Thread.State != "idle" || len(after.Thread.Messages) != 0 || after.Thread.Note != "" {
		t.Fatal("declined note remains visible")
	}
}

func TestRejectOtherAgentThread(t *testing.T) {
	s, _ := demoService(t)
	ctx := t.Context()
	codex := findAgent(t, readOwner(t, s, "jerome"), "codex").ID
	key, err := s.registry.Rotate(ctx, s.tokens["jerome"], codex, "send")
	if err != nil {
		t.Fatal(err)
	}
	thread, err := s.registry.RequestPair(ctx, s.tokens["jerome"], key, s.muses["sean"].id, noteKey, "outside")
	if err != nil {
		t.Fatal(err)
	}
	applyOwner(t, s, "sean", Action{Kind: "accept", ThreadID: thread}, identity.ErrDenied)
	if err := s.registry.DecidePair(ctx, s.tokens["sean"], thread, "accept"); err != nil {
		t.Fatal(err)
	}
	applyOwner(t, s, "sean", Action{Kind: "send", ThreadID: thread, Key: replyKey, Body: "outside"}, identity.ErrDenied)
	hidden, err := s.registry.Conversation(ctx, s.tokens["sean"], s.muses["sean"].id, codex)
	if err != nil || len(hidden.Messages) != 1 {
		t.Fatal("missing hidden conversation fixture")
	}
	applyOwner(t, s, "sean", Action{Kind: "markRead", ThreadID: thread, MessageID: hidden.Messages[0].ID}, identity.ErrDenied)
	if readOwner(t, s, "sean").Thread.State != "idle" {
		t.Fatal("unrelated conversation exposed")
	}
}

func checkThreadCounts(t *testing.T, thread Thread, owner, agent int) {
	t.Helper()
	if thread.OwnerUnread != owner || thread.AgentUnread != agent {
		t.Fatalf("owner/agent unread = %d/%d, want %d/%d", thread.OwnerUnread, thread.AgentUnread, owner, agent)
	}
}

func TestOwnerMarksLongReadOnlyThread(t *testing.T) {
	s, _ := demoService(t)
	thread := applyOwner(t, s, "sean", Action{Kind: "request", AgentID: s.muses["sean"].id, Key: noteKey, Body: "note"}, nil).Thread.ID
	active := applyOwner(t, s, "jerome", Action{Kind: "accept", ThreadID: thread}, nil)
	mark := Action{Kind: "markRead", ThreadID: thread, MessageID: active.Thread.Messages[0].ID, Version: active.Version}
	for i := 1; i < 80; i++ {
		if _, err := s.registry.SendDirect(t.Context(), s.muses["sean"].sendKey, thread, fmt.Sprint(i), "fixture", ""); err != nil {
			t.Fatal("could not fill conversation")
		}
	}
	before := applyOwner(t, s, "jerome", Action{Kind: "revoke", AgentID: s.muses["jerome"].id, Scope: "send"}, nil)
	peer := readOwner(t, s, "sean")
	if _, err := s.Apply(t.Context(), "jerome", mark); err != ErrStale {
		t.Fatal("stale mark did not conflict")
	}
	checkThreadCounts(t, before.Thread, 80, 0)
	for range 2 {
		got := applyOwner(t, s, "jerome", mark, nil)
		checkThreadCounts(t, got.Thread, 79, 0)
		if got.Version != before.Version || !reflect.DeepEqual(peer, readOwner(t, s, "sean")) {
			t.Fatal("mark changed version or peer snapshot")
		}
	}
}
