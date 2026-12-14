package identity

import (
	"testing"
	"time"
)

func TestRemoteInboxAndThreadBinding(t *testing.T) {
	r, a, b, _ := museClients(t)
	ctx := t.Context()
	pico, key := remoteAgent(t, r, a.Owner)
	other, otherKey := remoteAgent(t, r, b.Owner)
	foreign := shareThread(t, r, a, other, "other")
	thread := releaseLink(t, r, b, pico, "start")
	for _, wrong := range []string{"", b.Keys.Read, a.Owner.Token} {
		if _, err := r.RemoteStatus(ctx, wrong); err != ErrDenied {
			t.Fatal("remote status accepted non-remote bearer", err)
		}
		if got, err := r.RemoteInbox(ctx, wrong, ""); err != ErrDenied || got != nil {
			t.Fatal("remote read accepted non-remote bearer", err)
		}
	}
	state, err := r.RemoteStatus(ctx, key)
	if err != nil || state.Address != "@alex/pico" || state.AutoReply || state.Threads == nil || len(state.Threads) != 0 {
		t.Fatal("unapproved contacts", state, err)
	}
	if got, err := r.RemoteInbox(ctx, key, ""); err != nil || got == nil || len(got) != 0 {
		t.Fatal("unapproved mail", got, err)
	}
	if _, err := r.RemoteSend(ctx, key, thread, "early", "hello", ""); err != ErrDenied {
		t.Fatal("early delivery", err)
	}
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	guest := remoteGuest(t, r, pico)
	now := r.now().UTC()
	r.now = func() time.Time { return now }
	id, err := r.GuestSend(ctx, guest.Secret, "hello", "hola", "")
	if err != nil {
		t.Fatal(err)
	}
	state, err = r.RemoteStatus(ctx, key)
	if err != nil || len(state.Threads) != 2 || state.Threads[0].Peer != guest.Address || state.Threads[1] != (RemoteThread{ThreadID: thread, Peer: b.Agent.Address}) {
		t.Fatal("incorrect authorized threads", state, err)
	}
	room := state.Threads[0].ThreadID
	items, err := r.RemoteInbox(ctx, key, "")
	if err != nil || len(items) != 3 || items[0].Body != firstNote || items[0].ThreadID != thread || items[0].From != b.Agent.Address || items[1].From != guest.Address ||
		items[2] != (RemoteMessage{ID: id, ThreadID: room, Body: "hola", From: guest.Address, At: now}) {
		t.Fatal("incorrect queue", items, err)
	}
	for _, target := range []string{"", thread, foreign} {
		if err := r.RemoteAck(ctx, key, target, id); err != ErrDenied {
			t.Fatal("ack outside room", err)
		}
		if _, err := r.RemoteSend(ctx, key, target, "answer", "hi", id); err != ErrDenied {
			t.Fatal("reply outside room", err)
		}
	}
	if _, err := r.RemoteSend(ctx, otherKey, room, "x", "hi", ""); err != ErrDenied {
		t.Fatal("foreign send", err)
	}
	if err := r.RemoteAck(ctx, otherKey, room, id); err != ErrDenied {
		t.Fatal("foreign ack", err)
	}
	answer, err := r.RemoteSend(ctx, key, room, "answer", "hi", id)
	if err != nil || answer == "" {
		t.Fatal("send", err)
	}
	if again, err := r.RemoteSend(ctx, key, room, "answer", "hi", id); err != nil || again != answer {
		t.Fatal("retry", err)
	}
	if _, err := r.RemoteSend(ctx, key, thread, "answer", "hi", ""); err != ErrDenied {
		t.Fatal("replayed key across rooms", err)
	}
	if err := r.RemoteAck(ctx, key, room, answer); err != ErrDenied {
		t.Fatal("ack sent message", err)
	}
	got, err := r.GuestInbox(ctx, guest.Secret)
	if err != nil || len(got) != 1 || got[0].ID != answer || got[0].ReplyTo != id || got[0].Body != "hi" {
		t.Fatal("guest did not receive answer", got, err)
	}
	for range 2 {
		if err := r.RemoteAck(ctx, key, room, id); err != nil {
			t.Fatal("ack", err)
		}
	}
	if err := r.ReviewGuest(ctx, a.Owner.Token, guest.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RemoteSend(ctx, key, room, "answer", "hi", id); err != ErrDenied {
		t.Fatal("retry after revocation", err)
	}
	if got, err := r.RemoteInbox(ctx, key, ""); err != nil || len(got) != 1 || got[0] != items[0] {
		t.Fatal("revoked or acknowledged mail", got, err)
	}
	local, err := r.RemoteSend(ctx, key, thread, "manual", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	denyReplySource(t, r, b, autoReply(b, thread, local, 4))
	if err := r.SetMessageType(ctx, b.Owner.Token, thread, "message", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RemoteSend(ctx, key, thread, "blocked", "text", ""); err != ErrDenied {
		t.Fatal("ignored owner policy", err)
	}
	if _, err := r.RemoteSend(ctx, key, thread, "manual", "test", ""); err != ErrDenied {
		t.Fatal("retry ignored owner policy", err)
	}
	if err := r.SetMessageType(ctx, b.Owner.Token, thread, "message", true); err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, b, "thread", thread, true)
	if _, err := r.RemoteSend(ctx, key, thread, "stopped", "text", ""); err != ErrDenied {
		t.Fatal("ignored stop", err)
	}
	if got, err := r.RemoteInbox(ctx, key, ""); err != nil || len(got) != 1 {
		t.Fatal("manual read during stop", got, err)
	}
	if err := r.Disable(ctx, a.Owner.Token, pico.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RemoteStatus(ctx, key); err != ErrDenied {
		t.Fatal("disabled key", err)
	}
	if _, err := r.RemoteInbox(ctx, key, ""); err != ErrDenied {
		t.Fatal("disabled inbox", err)
	}
}

func TestRemotePagesBoundToLiveIncomingText(t *testing.T) {
	r, a, b, _ := museClients(t)
	ctx := t.Context()
	pico, key := remoteAgent(t, r, a.Owner)
	_, foreign := remoteAgent(t, r, b.Owner)
	lease := listenRemote(t, r, key, true)
	var last GuestPass
	for range 25 {
		last = remoteGuest(t, r, pico)
	}
	thread := shareThread(t, r, b, pico, "start")
	page, err := r.RemoteCheck(ctx, key, lease.PublicKey, "")
	if err != nil || len(page) != 25 || page[24].From != last.Address {
		t.Fatal("wrong first page", len(page), err)
	}
	after := page[24].ID
	if err := r.RemoteAck(ctx, key, page[24].ThreadID, after); err != nil {
		t.Fatal(err)
	}
	if got, err := r.RemoteInbox(ctx, key, after); err != nil || len(got) != 1 || got[0].ThreadID != thread || got[0].Body != firstNote {
		t.Error("manual page after ack", len(got), err)
	}
	if got, err := r.RemoteCheck(ctx, key, lease.PublicKey, after); err != nil || len(got) != 1 || got[0].ThreadID != thread || got[0].Body != firstNote {
		t.Error("listener page after ack", len(got), err)
	}
	if got, err := r.RemoteCheck(ctx, key, newToken(), after); err != ErrDenied || got != nil {
		t.Error("cursor bypassed listener", err)
	}
	outgoing, err := r.RemoteSend(ctx, key, thread, "hi", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"bad", newID(), outgoing} {
		if got, err := r.RemoteInbox(ctx, key, bad); err != ErrDenied || got != nil {
			t.Error("invalid cursor", err)
		}
	}
	if got, err := r.RemoteInbox(ctx, foreign, after); err != ErrDenied || got != nil {
		t.Error("foreign cursor", err)
	}
	stopDelivery(t, r, a, "thread", page[24].ThreadID, true)
	if got, err := r.RemoteCheck(ctx, key, lease.PublicKey, after); err != ErrDenied || got != nil {
		t.Error("cursor for stopped thread", err)
	}
	if got, err := r.RemoteInbox(ctx, key, after); err != nil || len(got) != 1 || got[0].ThreadID != thread {
		t.Error("manual cursor affected by stop", err)
	}
	if err := r.LeaveGuest(ctx, last.Secret); err != nil {
		t.Fatal(err)
	}
	if got, err := r.RemoteInbox(ctx, key, after); err != ErrDenied || got != nil {
		t.Error("cursor for closed thread", err)
	}
}
