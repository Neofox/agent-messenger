package identity

import (
	"fmt"
	"testing"
	"time"
)

func setLimits(t *testing.T, r *Registry, a enrollment, limits AutomationLimits) {
	t.Helper()
	if err := r.SetAutomationLimits(t.Context(), a.Owner.Token, limits); err != nil {
		t.Fatal(err)
	}
}

func stopDelivery(t *testing.T, r *Registry, a enrollment, scope, target string, stop bool) {
	t.Helper()
	if err := r.SetAutomationStop(t.Context(), a.Owner.Token, scope, target, stop); err != nil {
		t.Fatalf("%s stop=%t: %v", scope, stop, err)
	}
}

func TestAutomationMessagesRetriesAndRestart(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	now := r.now()
	thread := allowTasks(t, r, a, b, "open")
	g := activeGroup(t, r, c, a, b)
	setLimits(t, r, a, AutomationLimits{Messages: 2, Turns: 50, Burst: 12, Executions: 1})
	id := postGroup(t, r, a, g, "group", "one", "")
	denyShare(t, r, a.Keys.Send, fileUpload(thread, "file", []byte("x")))
	denyGroupShare(t, r, a.Keys.Send, groupFile(g, "file", []byte("x")))
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "task", now.Add(time.Hour).UTC().Format(time.RFC3339), "Review"); err != ErrDenied {
		t.Fatal("task bypassed sender limit", err)
	}
	if _, err := r.ClientStart(ctx, a.Keys.Send, c.Agent.Address, "request", "text"); err != ErrDenied {
		t.Fatal("first note bypassed sender limit", err)
	}
	denyStart(t, r, a.Keys.Send, "extra", "propose", c.Agent.Address)
	before, _ := r.AuditVersion(ctx, a.Owner.Token)
	for range 8 {
		denyPost(t, r, a.Keys.Send, g, "group", "changed", "")
		if got := postGroup(t, r, a, g, "group", "one", ""); got != id {
			t.Fatal("duplicate delivery")
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	r.now = func() time.Time { return now }
	denyPost(t, r, a.Keys.Send, g, "group", "one", "")
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "new", "x", ""); err != ErrDenied {
		t.Fatal("reopening reset usage", err)
	}
	if after, err := r.AuditVersion(ctx, a.Owner.Token); err != nil || after != before {
		t.Fatal("retry changed audit")
	}
	now = now.Add(time.Hour)
	mustShare(t, r, a, fileUpload(thread, "file", []byte("x")))
	mustGroupShare(t, r, a, groupFile(g, "file2", []byte("x")))
	denyPost(t, r, a.Keys.Send, g, "new", "x", "")
}

func TestAutomationTurnsAndLoopGuard(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	now := r.now()
	r.now = func() time.Time { return now }
	setLimits(t, r, a, AutomationLimits{Messages: 50, Turns: 4, Burst: 2, Executions: 1})
	thread := shareThread(t, r, a, b, "open")
	send := func(from enrollment, key string, want error) string {
		t.Helper()
		got, err := r.SendDirect(ctx, from.Keys.Send, thread, key, "identical", "")
		if err != want || (got == "") != (want != nil) {
			t.Fatalf("%s: got %s %v, want %v", key, got, err, want)
		}
		return got
	}
	send(a, "same", nil)
	first := send(b, "reply", nil)
	send(a, "again", nil)
	send(b, "last", ErrDenied)
	if send(b, "reply", nil) != first {
		t.Fatal("loop guard consumed retry")
	}
	now = now.Add(30 * time.Second)
	send(b, "last", nil)
	send(a, "hourly", ErrDenied)
	now = now.Add(time.Hour)
	send(a, "hourly", nil)
	g := activeGroup(t, r, a, b)
	postGroup(t, r, a, g, "a", "a", "")
	postGroup(t, r, b, g, "b", "b", "")
	postGroup(t, r, a, g, "c", "c", "")
	denyPost(t, r, b.Keys.Send, g, "d", "d", "")
}

func TestAutomationConcurrentBudget(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, profile := groupClients(t)
	thread := shareThread(t, r, a, b, "first")
	g := activeGroup(t, r, a, b)
	setLimits(t, r, a, AutomationLimits{Messages: 1, Turns: 20, Burst: 12, Executions: 1})
	other := profile.reopen(t)
	other.now = r.now
	results := make(chan error, 2)
	go func() { _, err := r.SendDirect(ctx, b.Keys.Send, thread, "next", "next", ""); results <- err }()
	go func() {
		_, err := other.GroupSend(ctx, b.Keys.Send, g.GroupID, g.Audience, "group", "next", "")
		results <- err
	}()
	if x, y := <-results, <-results; !(x == nil && y == ErrDenied || y == nil && x == ErrDenied) {
		t.Fatal("concurrent budget", x, y)
	}
}

func TestAutomationStops(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "first")
	g := activeGroup(t, r, c, a, b)
	postGroup(t, r, b, g, "one", "hi", "")
	u := fileUpload(thread, "file", []byte("x"))
	mustShare(t, r, a, u)
	task := requestTask(t, r, a, thread, "task", r.now().Add(time.Hour).UTC().Format(time.RFC3339))
	stopDelivery(t, r, a, "thread", thread, true)
	denyShare(t, r, a.Keys.Send, u)
	denyTask(t, r, b.Keys.Send, thread, task, "ok", "accept", "")
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "x", "hi", ""); err != ErrDenied {
		t.Fatal("thread stop", err)
	}
	postGroup(t, r, b, g, "two", "hi", "")
	stopDelivery(t, r, a, "group", g.GroupID, true)
	denyPost(t, r, b.Keys.Send, g, "one", "hi", "")
	denyGroupShare(t, r, c.Keys.Send, groupFile(g, "file", []byte("x")))
	stopDelivery(t, r, a, "agent", a.Agent.ID, true)
	stopDelivery(t, r, a, "thread", thread, false)
	stopDelivery(t, r, a, "group", g.GroupID, false)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	denyPost(t, r, b.Keys.Send, g, "three", "hi", "")
	denyShare(t, r, a.Keys.Send, u)
	denyStart(t, r, c.Keys.Send, "another", "start2", a.Agent.Address)
	if _, err := r.ClientStart(ctx, c.Keys.Send, a.Agent.Address, "contact", "hi"); err != ErrDenied {
		t.Fatal("contact with stopped agent", err)
	}
	shareThread(t, r, b, c, "unrelated")
	stopDelivery(t, r, a, "project", "kite", true)
	stopDelivery(t, r, a, "agent", a.Agent.ID, false)
	denyPost(t, r, b.Keys.Send, g, "three", "hi", "")
	denyShare(t, r, a.Keys.Send, u)
	stopDelivery(t, r, a, "project", "kite", false)
	denyTask(t, r, b.Keys.Send, thread, task, "ok", "accept", "")
	if got := ownerTasks(t, r, a.Owner, thread); len(got.Items) != 1 || got.Items[0].State != "stopped" {
		t.Fatal("task revived", got)
	}
	postGroup(t, r, b, g, "three", "hi", "")
}

func TestAutomationAuthority(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := startLink(t, r, a, b, "start")
	for _, bad := range []struct{ token, scope, target string }{
		{b.Owner.Token, "thread", thread}, {b.Owner.Token, "agent", a.Agent.ID}, {a.Keys.Send, "agent", a.Agent.ID},
		{a.Owner.Token, "group", thread}, {a.Owner.Token, "project", "unknown"},
	} {
		if err := r.SetAutomationStop(ctx, bad.token, bad.scope, bad.target, true); err != ErrDenied {
			t.Fatal("unauthorized stop", bad.scope, err)
		}
	}
	stopDelivery(t, r, a, "thread", thread, true)
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != ErrDenied {
		t.Fatal("released stopped first note")
	}
	stopDelivery(t, r, a, "thread", thread, false)
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != nil {
		t.Fatal(err)
	}
	if err := r.DecidePair(ctx, b.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, b, "project", "household", true)
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "send", "hi", ""); err != ErrDenied {
		t.Fatal("recipient stop bypass", err)
	}
	stopDelivery(t, r, b, "project", "household", false)
	setLimits(t, r, b, AutomationLimits{Messages: 2, Turns: 1, Burst: 12, Executions: 1})
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "send", "hi", ""); err != ErrDenied {
		t.Fatal("turn limit bypass", err)
	}
}

func TestAutomationExecutionBudgetAndStop(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	setLimits(t, r, a, AutomationLimits{Messages: 30, Turns: 30, Burst: 12, Executions: 1})
	approve := func(i int, executor enrollment) Approval {
		thread := allowTasks(t, r, a, executor, fmt.Sprintf("start%d", i))
		p := reservation(t, r, a, executor, thread, fmt.Sprintf("proposal%d", i))
		updateTask(t, r, executor, thread, p.TaskID, "yes", "accept", "")
		if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := approve(1, b)
	run := func() string {
		id, err := r.ExecuteApproval(ctx, b.Keys.Send, p.ThreadID, p.TaskID, "receipt", p.Venue, p.Slot)
		if err != nil || id == "" {
			t.Fatal("execute", err)
		}
		return id
	}
	if first := run(); run() != first {
		t.Fatal("execution duplicated")
	}
	second := approve(2, c)
	denyExecution(t, r, c.Keys.Send, "receipt", second)
	stopDelivery(t, r, a, "project", "kite", true)
	denyExecution(t, r, b.Keys.Send, "receipt", p)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	stopDelivery(t, r, a, "project", "kite", false)
	now := r.now().Add(time.Hour)
	r.now = func() time.Time { return now }
	denyExecution(t, r, c.Keys.Send, "receipt", second)
}

func TestAutomationGroupProposalBoundary(t *testing.T) {
	r, a, b, _, _ := groupClients(t)
	setLimits(t, r, a, AutomationLimits{Messages: 1, Turns: 1, Burst: 1, Executions: 1})
	g := activeGroup(t, r, a, b)
	denyPost(t, r, a.Keys.Send, g, "new", "x", "")
	postGroup(t, r, b, g, "other", "x", "")
}

func TestAutomationStopRollback(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "thread")
	task := requestTask(t, r, a, thread, "task", r.now().Add(time.Hour).UTC().Format(time.RFC3339))
	if _, err := r.db.Exec(`CREATE TRIGGER failed_stop BEFORE INSERT ON audit_events WHEN NEW.kind='automation_stopped'
        BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := r.SetAutomationStop(ctx, a.Owner.Token, "agent", a.Agent.ID, true); err != errStore {
		t.Fatal("unaudited stop", err)
	}
	updateTask(t, r, b, thread, task, "accept", "accept", "")
	status, err := r.Automation(ctx, a.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range status.Targets {
		if target.Stopped || target.Blocked {
			t.Fatal("stop escaped rollback", target)
		}
		if target.Scope == "thread" && target.Used != 2 {
			t.Fatal("owner turn count", target)
		}
	}
}

func TestAutomationBurstAcrossHourBoundary(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	now := r.now()
	r.now = func() time.Time { return now }
	setLimits(t, r, a, AutomationLimits{Messages: 50, Turns: 2, Burst: 1, Executions: 1})
	thread := shareThread(t, r, a, b, "open")
	g := activeGroup(t, r, a, b)
	postGroup(t, r, a, g, "a", "hello", "")
	now = now.Add(time.Hour - time.Second)
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "reply", "hello", ""); err != nil {
		t.Fatal(err)
	}
	postGroup(t, r, b, g, "b", "hello", "")
	now = now.Add(2 * time.Second)
	// The first post no longer counts as a turn. The change to B is still
	// only two seconds old, so another change must wait 28 more seconds.
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "last", "hello", ""); err != ErrDenied {
		t.Fatal("hour cutoff reset the burst counter", err)
	}
	denyPost(t, r, a.Keys.Send, g, "c", "hello", "")
	now = now.Add(28 * time.Second)
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "last", "hello", ""); err != nil {
		t.Fatal("expired post still charged as an hourly turn", err)
	}
	postGroup(t, r, a, g, "c", "hello", "")
}
