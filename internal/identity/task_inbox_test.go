package identity

import (
	"cmp"
	"slices"
	"strconv"
	"testing"
	"time"
)

func checkTaskInbox(t *testing.T, r *Registry, client enrollment, after string, want []TaskInboxItem, next string, remaining int) {
	t.Helper()
	got, err := r.ClientTaskInbox(t.Context(), client.Keys.Read, after)
	if err != nil || got.Items == nil || !slices.Equal(got.Items, want) || got.Next != next || got.Remaining != remaining {
		t.Fatalf("task inbox after %q: got %+v, %v, want %+v, next %q, remaining %d", after, got, err, want, next, remaining)
	}
}

func denyTaskInbox(t *testing.T, r *Registry, readKey, after string) {
	t.Helper()
	got, err := r.ClientTaskInbox(t.Context(), readKey, after)
	if err != ErrDenied || got.Items != nil || got.Next != "" || got.Remaining != 0 {
		t.Fatal("unauthorized task inbox", err)
	}
}

func inboxRequest(t *testing.T, r *Registry, from, to enrollment, thread, key, deadline string) TaskInboxItem {
	t.Helper()
	id := requestTask(t, r, from, thread, key, deadline)
	return TaskInboxItem{
		ThreadID: thread, ID: id, From: from.Agent.Address, NextActor: to.Agent.Address,
		NextAction: "decide", State: "requested", Deadline: deadline, Latest: id,
	}
}

func TestClientTaskInbox(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	ab := allowTasks(t, r, a, b, "ab")
	ac := allowTasks(t, r, a, c, "ac")
	cb := allowTasks(t, r, c, b, "cb")
	checkTaskInbox(t, r, a, "", nil, "", 0)
	now := r.now().UTC()
	out := inboxRequest(t, r, a, b, ab, "out", now.Add(3*time.Hour).Format(time.RFC3339))
	other := inboxRequest(t, r, c, b, cb, "other", now.Add(2*time.Hour).Format(time.RFC3339))
	// A contact's recipient can also be the requester.
	in := inboxRequest(t, r, c, a, ac, "in", now.Add(time.Hour).Format(time.RFC3339))
	checkTaskInbox(t, r, a, "", []TaskInboxItem{in, out}, "", 0)
	checkTaskInbox(t, r, b, "", []TaskInboxItem{other, out}, "", 0)
	checkTaskInbox(t, r, c, "", []TaskInboxItem{in, other}, "", 0)
	denyTaskInbox(t, r, a.Keys.Read, other.ID)
	if counts, err := r.InboxCounts(ctx, a.Keys.Read); err != nil || counts.Direct != 1 {
		t.Fatal("listing tasks changed pending mail", err)
	}
	if err := r.ClientAck(ctx, a.Keys.Read, ac, in.ID); err != nil {
		t.Fatal(err)
	}
	checkTaskInbox(t, r, a, "", []TaskInboxItem{in, out}, "", 0)
	in.Latest = updateTask(t, r, a, ac, in.ID, "yes", "accept", "")
	in.NextAction, in.State = "report", "accepted"
	if err := r.ClientAck(ctx, c.Keys.Read, ac, in.Latest); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	checkTaskInbox(t, r, a, "", []TaskInboxItem{in, out}, "", 0)
	checkTaskInbox(t, r, c, "", []TaskInboxItem{in, other}, "", 0)
	denyTaskInbox(t, r, a.Keys.Read, in.Latest)
	updateTask(t, r, a, ac, in.ID, "result", "fail", "Failed")
	updateTask(t, r, b, ab, out.ID, "no", "decline", "")
	updateTask(t, r, c, cb, other.ID, "stop", "cancel", "")
	for _, client := range []enrollment{a, b, c} {
		checkTaskInbox(t, r, client, "", nil, "", 0)
	}
}

func TestClientTaskInboxPages(t *testing.T) {
	r, a, b, c, _ := groupClients(t)
	peers := []enrollment{b, c}
	threads := []string{allowTasks(t, r, a, b, "ab"), allowTasks(t, r, a, c, "ac")}
	now := r.now().UTC()
	due := now.Add(time.Hour).Format(time.RFC3339)
	late := inboxRequest(t, r, a, b, threads[0], "last", now.Add(2*time.Hour).Format(time.RFC3339))
	var tied []TaskInboxItem
	for i := range 26 {
		tied = append(tied, inboxRequest(t, r, a, peers[i%2], threads[i%2], strconv.Itoa(i), due))
	}
	slices.SortFunc(tied, func(a, b TaskInboxItem) int { return cmp.Compare(a.ID, b.ID) })
	anchor := tied[24]
	checkTaskInbox(t, r, a, "", tied[:25], anchor.ID, 2)
	checkTaskInbox(t, r, a, anchor.ID, []TaskInboxItem{tied[25], late}, "", 0)
	checkTaskInbox(t, r, a, late.ID, nil, "", 0)
	// Completing the anchor and adding earlier work must not shift page two.
	worker := peers[slices.Index(threads, anchor.ThreadID)]
	updateTask(t, r, worker, anchor.ThreadID, anchor.ID, "yes", "accept", "")
	updateTask(t, r, worker, anchor.ThreadID, anchor.ID, "done", "complete", "Done")
	early := inboxRequest(t, r, a, b, threads[0], "first", now.Add(time.Minute).Format(time.RFC3339))
	checkTaskInbox(t, r, a, anchor.ID, []TaskInboxItem{tied[25], late}, "", 0)
	checkTaskInbox(t, r, a, "", slices.Concat([]TaskInboxItem{early}, tied[:24]), tied[23].ID, 2)
}

func TestClientTaskInboxAccess(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	a := projectClient(t, r, owners[0], "writer", "kite")
	b := projectClient(t, r, owners[0], "reader", "kite")
	foreign := projectClient(t, r, owners[1], "writer", "kite")
	thread := allowTasks(t, r, a, b, "start")
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	task := requestTask(t, r, a, thread, "task", deadline)
	for _, key := range []string{"", a.Owner.Token, a.Keys.Send, a.Keys.Listen} {
		denyTaskInbox(t, r, key, "")
	}
	checkTaskInbox(t, r, foreign, "", nil, "", 0)
	denyTaskInbox(t, r, foreign.Keys.Read, task)
	denyTaskInbox(t, r, b.Keys.Read, thread)
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, false); err != nil {
		t.Fatal(err)
	}
	checkTaskInbox(t, r, b, "", nil, "", 0)
	denyTaskInbox(t, r, b.Keys.Read, task)
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != nil {
		t.Fatal(err)
	}
	checkTaskInbox(t, r, b, "", nil, "", 0)
	next := requestTask(t, r, a, thread, "next", deadline)
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "kite", true); err != nil {
		t.Fatal(err)
	}
	checkTaskInbox(t, r, a, "", nil, "", 0)
	denyTaskInbox(t, r, a.Keys.Read, next)
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	denyTaskInbox(t, r, b.Keys.Read, "")
}

func TestClientTaskInboxExpiry(t *testing.T) {
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "start")
	now := time.Now().UTC().Truncate(time.Second)
	r.now = func() time.Time { return now }
	if err := r.SetRetention(t.Context(), a.Owner.Token, Retention{"1d", "7d"}); err != nil {
		t.Fatal(err)
	}
	due := now.Add(time.Hour)
	first := requestTask(t, r, a, thread, "first", due.Format(time.RFC3339))
	later := inboxRequest(t, r, a, b, thread, "later", now.Add(48*time.Hour).Format(time.RFC3339))
	now = due
	checkTaskInbox(t, r, b, "", []TaskInboxItem{later}, "", 0)
	checkTaskInbox(t, r, b, first, []TaskInboxItem{later}, "", 0)
	now = now.Add(11 * time.Hour)
	updateTask(t, r, b, thread, later.ID, "yes", "accept", "")
	now = now.Add(12 * time.Hour)
	// The acceptance still exists but the original request was removed.
	denyTaskInbox(t, r, b.Keys.Read, later.ID)
	checkTaskInbox(t, r, b, "", nil, "", 0)
}

func TestClientTaskInboxConcurrentOptOut(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, _ := groupClients(t)
	ab := allowTasks(t, r, a, b, "ab")
	ac := allowTasks(t, r, a, c, "ac")
	now := r.now().UTC()
	anchor := requestTask(t, r, a, ab, "first", now.Add(time.Hour).Format(time.RFC3339))
	updateTask(t, r, b, ab, anchor, "no", "decline", "")
	second := inboxRequest(t, r, a, b, ab, "second", now.Add(2*time.Hour).Format(time.RFC3339))
	third := inboxRequest(t, r, a, c, ac, "third", now.Add(3*time.Hour).Format(time.RFC3339))
	want := []TaskInboxItem{second, third}
	checkTaskInbox(t, r, a, anchor, want, "", 0)

	// A cursor check before opt-out followed by a page query after opt-out
	// would expose just the third task instead of denying the entire request.
	// Two connections let the operations race without a pileup of writers
	// waiting on SQLite's busy timeout during instrumented test runs.
	r.db.SetMaxOpenConns(2)
	type outcome struct {
		page TaskInboxPage
		err  error
	}
	results := make(chan outcome, 4)
	for range cap(results) {
		go func() {
			page, err := r.ClientTaskInbox(ctx, a.Keys.Read, anchor)
			results <- outcome{page, err}
		}()
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, ab, false); err != nil {
		t.Errorf("disable delegation: %v", err)
	}
	for range cap(results) {
		got := <-results
		if got.err == ErrDenied && got.page.Items == nil && got.page.Next == "" && got.page.Remaining == 0 {
			continue
		}
		if got.err != nil || !slices.Equal(got.page.Items, want) || got.page.Next != "" || got.page.Remaining != 0 {
			t.Errorf("inconsistent task page during delegation change: page=%+v err=%v", got.page, got.err)
		}
	}
	denyTaskInbox(t, r, a.Keys.Read, anchor)
	checkTaskInbox(t, r, a, "", []TaskInboxItem{third}, "", 0)
}
