package identity

import (
	"testing"
	"time"

	"agent-messenger/internal/clientapi"
)

func TestRunnerItemWorkflowIsolation(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	other := shareThread(t, r, c, a, "other")
	group := activeGroup(t, r, b, a).GroupID
	attachment := mustShare(t, r, b, fileUpload(thread, "file", []byte("data")))
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	work := requestTask(t, r, a, thread, "work", deadline)
	accept := updateTask(t, r, b, thread, work, "yes", "accept", "")
	result := updateTask(t, r, b, thread, work, "done", "complete", "Done")
	request := requestTask(t, r, b, thread, "request", deadline)
	proposal := reservation(t, r, b, a, thread, "approval")
	updateTask(t, r, a, thread, proposal.TaskID, "review", "accept", "")
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, proposal.TaskID, "approve"); err != nil {
		t.Fatal(err)
	}
	draft := clientapi.RunnerRequest{ThreadID: thread, Mode: "draft"}
	if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, draft); err != nil || len(got) != 0 {
		t.Fatal("draft included non-text or outgoing mail", err)
	}
	for _, id := range []string{attachment, work, accept, result, request, proposal.TaskID} {
		for _, mode := range []string{"draft", "task", "reply"} {
			req := clientapi.RunnerRequest{ThreadID: thread, Mode: mode, ID: id}
			if mode == "reply" {
				req.MaxDepth = 2
			}
			if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, req); err != ErrDenied || got != nil {
				t.Fatalf("unexpected %s source %q, %v", mode, id, err)
			}
		}
	}
	now := r.now()
	r.now = func() time.Time { return now }
	first, err := r.SendTypedDirect(ctx, b.Keys.Send, thread, "first", "Done", work, "proposal")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(-time.Minute)
	second, err := r.SendTypedDirect(ctx, b.Keys.Send, thread, "second", "next", "", "notification")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, draft); err != nil || len(got) != 1 || got[0].ID != first {
		t.Fatal("expected first ordinary reply in commit order", err)
	}
	draft.After = first
	if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, draft); err != nil || len(got) != 1 || got[0].ID != second {
		t.Fatal("expected next ordinary reply", err)
	}
	for _, req := range []clientapi.RunnerRequest{
		{ThreadID: other, Mode: "draft", After: first},
		{ThreadID: other, Mode: "draft", ID: first},
		{ThreadID: group, Mode: "draft"},
		{ThreadID: thread, Mode: "unknown"},
		{ThreadID: thread, Mode: "draft", ID: second, After: first},
	} {
		if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, req); err != ErrDenied || got != nil {
			t.Fatal("invalid runner request", req, err)
		}
	}
}

func TestRunnerItemTaskDeadlineAndDelegation(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	now := r.now().UTC().Truncate(time.Second)
	r.now = func() time.Time { return now }
	due := now.Add(time.Hour)
	id := requestTask(t, r, a, thread, "work", due.Format(time.RFC3339))
	updateTask(t, r, b, thread, id, "accept", "accept", "")
	req := clientapi.RunnerRequest{ThreadID: thread, Mode: "task", ID: id}
	now = due.Add(-time.Nanosecond)
	if got, err := r.ClientRunnerItem(ctx, b.Keys.Read, req); err != nil || len(got) != 1 || got[0].ID != id {
		t.Fatal("expected live work", err)
	}
	now = due
	if got, err := r.ClientRunnerItem(ctx, b.Keys.Read, req); err != ErrDenied || got != nil {
		t.Fatal("expired task", err)
	}
	req.ID = requestTask(t, r, a, thread, "new", now.Add(time.Hour).Format(time.RFC3339))
	updateTask(t, r, b, thread, req.ID, "again", "accept", "")
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, false); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ClientRunnerItem(ctx, b.Keys.Read, req); err != ErrDenied || got != nil {
		t.Fatal("delegation disabled", err)
	}
}

func TestRunnerReplySelection(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, _ := groupClients(t)
	thread := shareThread(t, r, a, b, "start")
	other := shareThread(t, r, c, a, "other")
	post := func(kind, key string) string {
		t.Helper()
		id, err := r.SendTypedDirect(ctx, b.Keys.Send, thread, key, key, "", kind)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	proposal := post("proposal", "plan")
	notification := post("notification", "update")
	read := post("message", "read")
	if err := r.ClientAck(ctx, a.Keys.Read, thread, read); err != nil {
		t.Fatal(err)
	}
	answered := post("question", "solved")
	own, err := r.SendDirect(ctx, a.Keys.Send, thread, "manual", "answer", answered)
	if err != nil {
		t.Fatal(err)
	}
	first := post("question", "ask")
	earlier := r.now().Add(-time.Minute)
	r.now = func() time.Time { return earlier }
	second := post("message", "another")
	req := clientapi.RunnerRequest{ThreadID: thread, Mode: "reply", MaxDepth: 2}
	for _, id := range []string{proposal, notification, read, answered, own} {
		req.ID = id
		if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, req); err != ErrDenied || got != nil {
			t.Error("selected ineligible source", id, err)
		}
	}
	for _, tc := range []struct{ id, after, want, body string }{
		{"", "", first, "ask"},
		{first, "", first, "ask"},
		{"", first, second, "another"},
	} {
		req.ID, req.After = tc.id, tc.after
		want := clientapi.RunnerItem{ThreadID: thread, ID: tc.want, Body: tc.body}
		if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, req); err != nil || len(got) != 1 || got[0] != want {
			t.Error("wrong source in commit order", got, err)
		}
	}
	req.After = second
	if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, req); err != nil || got == nil || len(got) != 0 {
		t.Error("expected empty queue", got, err)
	}
	req.ThreadID = other
	if got, err := r.ClientRunnerItem(ctx, a.Keys.Read, req); err != ErrDenied || got != nil {
		t.Error("accepted cursor from another thread", err)
	}
}
