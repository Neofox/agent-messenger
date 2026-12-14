package identity

import (
	"fmt"
	"testing"
	"time"

	"agent-messenger/internal/clientapi"
)

func autoReply(e enrollment, thread, source string, limit int) clientapi.RunnerReply {
	grants := digests(e.Keys)
	return clientapi.RunnerReply{
		ThreadID: thread, ID: source, Body: "  답변 🌱  ", MaxDepth: limit,
		ReadDigest: grants.Read, ListenDigest: grants.Listen,
	}
}

func denyAutoReply(t *testing.T, r *Registry, key string, req clientapi.RunnerReply) {
	t.Helper()
	if id, err := r.ClientRunnerReply(t.Context(), key, req); err != ErrDenied || id != "" {
		t.Fatal("expected clean reply denial", id, err)
	}
}

func denyReplySource(t *testing.T, r *Registry, e enrollment, req clientapi.RunnerReply) {
	t.Helper()
	exact := clientapi.RunnerRequest{Mode: "reply", ThreadID: req.ThreadID, ID: req.ID, MaxDepth: req.MaxDepth}
	if items, err := r.ClientRunnerItem(t.Context(), e.Keys.Read, exact); err != ErrDenied || items != nil {
		t.Error("ineligible reply source selected", items, err)
	}
	denyAutoReply(t, r, e.Keys.Send, req)
}

func TestRunnerReplyDepthAndRestart(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "open")
	source := checkView(t, r, a, b, thread, "active", "", 1).Messages[0].ID
	for depth, sender := range []enrollment{b, a, b, a} {
		if depth > 0 {
			denyReplySource(t, r, sender, autoReply(sender, thread, source, depth))
		}
		req := autoReply(sender, thread, source, 4)
		id, err := r.ClientRunnerReply(ctx, sender.Keys.Send, req)
		if err != nil || id == "" {
			t.Fatal("reply", depth+1, err)
		}
		post, err := r.ClientSent(ctx, sender.Keys.Read, thread, id)
		if err != nil || post.Body != req.Body || post.ReplyTo != source || post.Type != "message" {
			t.Fatal("expected linked ordinary message", post, err)
		}
		row, err := r.queries.DirectByID(ctx, id)
		if err != nil || row.RequestKey != fmt.Sprintf("auto:%d:%s", depth+1, source) {
			t.Fatal("incorrect server depth key", row.RequestKey, err)
		}
		if depth == 1 {
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			r = profile.reopen(t)
		}
		denyReplySource(t, r, sender, req)
		source = id
	}
	denyReplySource(t, r, b, autoReply(b, thread, source, 4))
	req := clientapi.RunnerRequest{Mode: "reply", ThreadID: thread, MaxDepth: 4}
	if items, err := r.ClientRunnerItem(ctx, b.Keys.Read, req); err != nil || len(items) != 0 {
		t.Fatal("exhausted backlog would consume a turn", items, err)
	}
	if inbox, err := r.ClientInbox(ctx, b.Keys.Read, "all", ""); err != nil || len(inbox.Items) != 3 {
		t.Fatal("automatic replies acknowledged pending messages", err)
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "auto:1:"+source, "forged", source); err != ErrDenied {
		t.Fatal("sender forged automatic provenance")
	}
	manual, err := r.SendDirect(ctx, a.Keys.Send, thread, "manual", "auto:4:"+source, source)
	if err != nil {
		t.Fatal(err)
	}
	req.MaxDepth = 1
	if items, err := r.ClientRunnerItem(ctx, b.Keys.Read, req); err != nil || len(items) != 1 || items[0].ID != manual {
		t.Fatal("manual linked text should start a fresh chain", items, err)
	}
}

func TestRunnerReplyTombstone(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	if err := r.SetRetention(ctx, b.Owner.Token, Retention{Messages: "1d", Files: "1d"}); err != nil {
		t.Fatal(err)
	}
	thread := shareThread(t, r, a, b, "open")
	source := checkView(t, r, a, b, thread, "active", "", 1).Messages[0].ID
	first, err := r.ClientRunnerReply(ctx, b.Keys.Send, autoReply(b, thread, source, 2))
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.ClientRunnerReply(ctx, a.Keys.Send, autoReply(a, thread, first, 2))
	if err != nil {
		t.Fatal(err)
	}
	later := r.now().Add(25 * time.Hour)
	r.now = func() time.Time { return later }
	if _, err := r.ClientRead(ctx, a.Keys.Read, thread, first); err != ErrDenied {
		t.Fatal("ancestor should be expired", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	for _, id := range []string{source, second} {
		if _, err := r.ClientRead(ctx, b.Keys.Read, thread, id); err != nil {
			t.Fatal("expected retained incoming post", err)
		}
		denyReplySource(t, r, b, autoReply(b, thread, id, 2))
	}
	if _, err := r.ClientRunnerReply(ctx, b.Keys.Send, autoReply(b, thread, second, 3)); err != nil {
		t.Fatal("third reply should still be available", err)
	}
}

func TestRunnerReplyRechecksAuthority(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "open")
	source := checkView(t, r, a, b, thread, "active", "", 1).Messages[0].ID
	req := autoReply(b, thread, source, 2)
	denyAutoReply(t, r, b.Keys.Read, req)
	denyAutoReply(t, r, a.Keys.Send, req)
	denyAutoReply(t, r, a.Keys.Send, autoReply(a, thread, source, 2))
	for _, change := range []func(*clientapi.RunnerReply){
		func(p *clientapi.RunnerReply) { p.ReadDigest = digests(a.Keys).Read },
		func(p *clientapi.RunnerReply) { p.ListenDigest = digests(a.Keys).Listen },
		func(p *clientapi.RunnerReply) { p.ReadDigest, p.ListenDigest = p.ListenDigest, p.ReadDigest },
		func(p *clientapi.RunnerReply) { p.Body = "" },
		func(p *clientapi.RunnerReply) { p.MaxDepth = 5 },
		func(p *clientapi.RunnerReply) { p.ID = "" },
	} {
		bad := req
		change(&bad)
		denyAutoReply(t, r, b.Keys.Send, bad)
	}
	for _, scope := range []string{"read", "listen", "send"} {
		old := b
		replacement, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, scope)
		if err != nil {
			t.Fatal(err)
		}
		switch scope {
		case "read":
			b.Keys.Read = replacement
		case "listen":
			b.Keys.Listen = replacement
		case "send":
			b.Keys.Send = replacement
		}
		denyAutoReply(t, r, old.Keys.Send, autoReply(old, thread, source, 2))
	}
	req = autoReply(b, thread, source, 2)
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "listen"); err != nil {
		t.Fatal(err)
	}
	denyReplySource(t, r, b, req)
	var err error
	b.Keys.Listen, err = r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "listen")
	if err != nil {
		t.Fatal(err)
	}
	req = autoReply(b, thread, source, 2)
	stopDelivery(t, r, a, "thread", thread, true)
	denyReplySource(t, r, b, req)
	stopDelivery(t, r, a, "thread", thread, false)
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "message", false); err != nil {
		t.Fatal(err)
	}
	denyReplySource(t, r, b, req)
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "message", true); err != nil {
		t.Fatal(err)
	}
	setLimits(t, r, b, AutomationLimits{Messages: 1, Turns: 20, Burst: 10, Executions: 1})
	if _, err := r.ClientRunnerReply(ctx, b.Keys.Send, req); err != nil {
		t.Fatal("current grants rejected after rotation", err)
	}
	next, err := r.SendDirect(ctx, a.Keys.Send, thread, "next", "next", "")
	if err != nil {
		t.Fatal(err)
	}
	denyReplySource(t, r, b, autoReply(b, thread, next, 2))
}

func TestRunnerReplyIneligibleSources(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	guest, room := approvedGuest(t, r, b)
	msg, err := r.GuestSend(ctx, guest.Secret, "guest", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	denyReplySource(t, r, b, autoReply(b, room, msg, 2))
	thread := shareThread(t, r, a, b, "open")
	for _, kind := range []string{"proposal", "notification", "question", "message"} {
		source, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, kind, "question?", "", kind)
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "question":
			if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "manual", "answer", source); err != nil {
				t.Fatal(err)
			}
		case "message":
			if err := r.ClientAck(ctx, b.Keys.Read, thread, source); err != nil {
				t.Fatal(err)
			}
		}
		denyReplySource(t, r, b, autoReply(b, thread, source, 2))
	}
	denyReplySource(t, r, b, autoReply(b, thread, msg, 2))
}

func TestRunnerReplyConcurrentCommit(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "open")
	source := checkView(t, r, a, b, thread, "active", "", 1).Messages[0].ID
	other := profile.reopen(t)
	other.now = r.now
	results := make(chan error, 2)
	for i, worker := range []*Registry{r, other} {
		go func() {
			req := autoReply(b, thread, source, i+1)
			req.Body = fmt.Sprintf("answer %d", i)
			_, err := worker.ClientRunnerReply(ctx, b.Keys.Send, req)
			results <- err
		}()
	}
	if x, y := <-results, <-results; !(x == nil && y == ErrDenied || y == nil && x == ErrDenied) {
		t.Fatal("expected one competing reply", x, y)
	}
	checkView(t, r, a, b, thread, "active", "", 2)
}

func TestRunnerReplyAuditRollback(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "open")
	source := checkView(t, r, a, b, thread, "active", "", 1).Messages[0].ID
	req := autoReply(b, thread, source, 2)
	if _, err := r.db.Exec(`CREATE TRIGGER fail_reply BEFORE INSERT ON audit_events WHEN NEW.kind='message_received'
		BEGIN SELECT RAISE(ABORT, 'private detail'); END`); err != nil {
		t.Fatal(err)
	}
	if id, err := r.ClientRunnerReply(ctx, b.Keys.Send, req); id != "" || err != errStore {
		t.Fatal("failed audit leaked a receipt", id, err)
	}
	checkView(t, r, a, b, thread, "active", "", 1)
	if _, err := r.db.Exec("DROP TRIGGER fail_reply"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ClientRunnerReply(ctx, b.Keys.Send, req); err != nil {
		t.Fatal("failed attempt consumed source", err)
	}
}
