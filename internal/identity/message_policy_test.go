package identity

import (
	"slices"
	"testing"
	"time"
)

func TestDirectTypesAndPolicy(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	set := func(owner Owner, kind string, enabled bool) {
		t.Helper()
		if err := r.SetMessageType(ctx, owner.Token, thread, kind, enabled); err != nil {
			t.Fatal(kind, enabled, err)
		}
	}
	var reply string
	for _, kind := range []string{"message", "question", "proposal", "notification"} {
		id, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, kind, "Task accepted.", reply, kind)
		if err != nil {
			t.Fatal(kind, err)
		}
		got, err := r.ClientRead(ctx, b.Keys.Read, thread, id)
		if err != nil || got.Type != kind || got.ReplyTo != reply || got.Body != "Task accepted." {
			t.Fatal("wrong message", got, err)
		}
		if sent, err := r.ClientSent(ctx, a.Keys.Read, thread, id); err != nil || sent.Type != kind {
			t.Fatal("sent", err)
		}
		if retry, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, kind, got.Body, reply, kind); retry != id || err != nil {
			t.Fatal("retry", err)
		}
		if kind != "message" {
			if _, err := r.SendDirect(ctx, a.Keys.Send, thread, kind, got.Body, reply); err != ErrDenied {
				t.Fatal("retry changed type")
			}
		}
		set(a.Owner, kind, false)
		set(b.Owner, kind, false)
		set(a.Owner, kind, true)
		if _, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, kind, got.Body, reply, kind); err != ErrDenied {
			t.Fatal("retry bypassed block")
		}
		if _, err := r.SendTypedDirect(ctx, b.Keys.Send, thread, "new", "hello", "", kind); err != ErrDenied {
			t.Fatal("reverse send bypassed block")
		}
		if kind == "message" {
			denyShare(t, r, a.Keys.Send, fileUpload(thread, "upload", []byte("data")))
			if _, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "start", firstNote); err != ErrDenied {
				t.Fatal("opening replay bypassed peer block", err)
			}
		}
		reply = id
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "new", "chat", ""); err != ErrDenied {
		t.Fatal("restart lost policy")
	}
	views, err := r.ClientConversations(ctx, b.Owner.Token)
	if err != nil || len(views) != 1 || !slices.Equal(views[0].BlockedTypes, []string{"message", "notification", "proposal", "question"}) {
		t.Fatal("incorrect policy readback", err)
	}
	set(b.Owner, "question", true)
	if _, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, "question-new", "hi?", "", "question"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "task", "approval", "result", "system", "Question"} {
		if _, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, "forge", "hello", reply, bad); err != ErrDenied {
			t.Fatal("forged type", bad)
		}
		if err := r.SetMessageType(ctx, a.Owner.Token, thread, bad, false); err != ErrDenied {
			t.Fatal("unexpected type on Household contact", bad)
		}
	}
	if err := r.SetMessageType(ctx, a.Keys.Send, thread, "message", false); err != ErrDenied {
		t.Fatal("agent changed owner's permissions")
	}
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "disconnect"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetMessageType(ctx, b.Owner.Token, thread, "message", true); err != ErrDenied {
		t.Fatal("changed policy on closed contact")
	}
	newThread := shareThread(t, r, a, b, "again")
	if _, err := r.SendDirect(ctx, a.Keys.Send, newThread, "new", "chat", ""); err != nil {
		t.Fatal("new link inherited closed link's policy", err)
	}
}

func TestDelegatedTypesAndPolicy(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "start")
	due := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	set := func(kind string, enabled bool) {
		t.Helper()
		if err := r.SetMessageType(ctx, a.Owner.Token, thread, kind, enabled); err != nil {
			t.Fatal(kind, err)
		}
	}
	task := requestTask(t, r, a, thread, "task", due)
	accepted := updateTask(t, r, b, thread, task, "ok", "accept", "")
	result := updateTask(t, r, b, thread, task, "done", "complete", "Done")
	approval := reservation(t, r, a, b, thread, "approve")
	for id, kind := range map[string]string{task: "task", accepted: "task", result: "result", approval.TaskID: "approval"} {
		sentBy := a.Keys.Read
		if id == accepted || id == result {
			sentBy = b.Keys.Read
		}
		if sent, err := r.ClientSent(ctx, sentBy, thread, id); err != nil || sent.Type != kind {
			t.Fatal(kind, sent.Type, err)
		}
		if _, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, "forge", "hello", task, kind); err != ErrDenied {
			t.Fatal("forged workflow message", kind)
		}
	}
	set("approval", false)
	if _, err := r.RequestApproval(ctx, a.Keys.Send, thread, "more", approval.Venue, approval.Slot, approval.Deadline); err != ErrDenied {
		t.Fatal("approval block bypassed")
	}
	set("approval", true)
	if _, err := r.UpdateTask(ctx, b.Keys.Send, thread, approval.TaskID, "revive", "accept", ""); err != ErrDenied {
		t.Fatal("approval revived")
	}
	next := requestTask(t, r, a, thread, "review", due)
	set("task", false)
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "extra", due, "Review"); err != ErrDenied {
		t.Fatal("task block bypassed")
	}
	set("task", true)
	if _, err := r.UpdateTask(ctx, b.Keys.Send, thread, next, "revive", "accept", ""); err != ErrDenied {
		t.Fatal("task revived")
	}
	open := requestTask(t, r, a, thread, "another", due)
	updateTask(t, r, b, thread, open, "accept", "accept", "")
	set("result", false)
	if _, err := r.UpdateTask(ctx, b.Keys.Send, thread, task, "done", "complete", "Done"); err != ErrDenied {
		t.Fatal("result retry bypassed policy")
	}
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "extra", due, "Review"); err != ErrDenied {
		t.Fatal("unfinishable task")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	set("result", true)
	if _, err := r.UpdateTask(ctx, b.Keys.Send, thread, open, "finish", "complete", "late"); err != ErrDenied {
		t.Fatal("stopped task resumed")
	}
}

func TestMessageTypesStopApprovalWithoutCrossingContacts(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "first")
	other := allowTasks(t, r, a, c, "second")
	p := reservation(t, r, a, b, thread, "approval")
	updateTask(t, r, b, thread, p.TaskID, "review", "accept", "")
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != nil {
		t.Fatal(err)
	}
	// Blocking ordinary tasks cannot stop an approved reservation.
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "task", false); err != nil {
		t.Fatal(err)
	}
	p.Status = "approved"
	checkApprovals(t, r, a.Owner, p)
	due := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	requestTask(t, r, a, other, "extra", due)
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "result", false); err != nil {
		t.Fatal(err)
	}
	denyExecution(t, r, b.Keys.Send, "execute", p)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "result", true); err != nil {
		t.Fatal(err)
	}
	denyExecution(t, r, b.Keys.Send, "execute", p)
	p.Status = "closed"
	checkApprovals(t, r, a.Owner, p)
}
