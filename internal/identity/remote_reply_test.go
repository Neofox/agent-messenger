package identity

import (
	"sync"
	"testing"
)

func TestRemoteReplyRequiresConsentAndPendingText(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := museClients(t)
	pico, key := remoteAgent(t, r, a.Owner)
	guest := remoteGuest(t, r, pico)
	thread := shareThread(t, r, b, pico, "open")
	messages, err := r.RemoteInbox(ctx, key, "")
	if err != nil || len(messages) != 2 {
		t.Fatal("setup", messages, err)
	}
	intro := messages[0]
	id, err := r.GuestSend(ctx, guest.Secret, "hello", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	lease := listenRemote(t, r, key, true)
	deny := func(public, room, source string) {
		t.Helper()
		if got, err := r.RemoteReply(ctx, key, public, room, source, "answer"); err != ErrDenied || got != "" {
			t.Fatal("unexpected automatic reply", got, err)
		}
	}
	deny(lease.PublicKey, intro.ThreadID, id)
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, true); err != nil {
		t.Fatal(err)
	}
	if status, err := r.RemoteStatus(ctx, key); err != nil || !status.AutoReply {
		t.Fatal("missing setting", err)
	}
	deny("", intro.ThreadID, id)
	deny(newToken(), intro.ThreadID, id)
	deny(lease.PublicKey, thread, id)
	deny(lease.PublicKey, intro.ThreadID, intro.ID)
	if err := r.SetMessageType(ctx, a.Owner.Token, intro.ThreadID, "message", false); err != nil {
		t.Fatal(err)
	}
	deny(lease.PublicKey, intro.ThreadID, id)
	if err := r.SetMessageType(ctx, a.Owner.Token, intro.ThreadID, "message", true); err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, a, "thread", intro.ThreadID, true)
	deny(lease.PublicKey, intro.ThreadID, id)
	stopDelivery(t, r, a, "thread", intro.ThreadID, false)
	if _, err := r.RemoteReply(ctx, key, lease.PublicKey, intro.ThreadID, id, "  "); err != ErrDenied {
		t.Fatal("empty reply", err)
	}
	results := make(chan error, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, err := r.RemoteReply(ctx, key, lease.PublicKey, intro.ThreadID, id, "answer")
			results <- err
		})
	}
	wg.Wait()
	close(results)
	replies := 0
	for err := range results {
		if err == nil {
			replies++
		} else if err != ErrDenied {
			t.Fatal(err)
		}
	}
	if replies != 1 {
		t.Fatal("expected one accepted reply", replies)
	}
	got, err := r.GuestInbox(ctx, guest.Secret)
	if err != nil || len(got) != 1 || got[0].Body != "answer" || got[0].ReplyTo != id {
		t.Fatal("incorrect automatic reply", got, err)
	}
	if items, err := r.RemoteCheck(ctx, key, lease.PublicKey, ""); err != nil || len(items) != 2 || items[0] != intro || items[1] != messages[1] {
		t.Fatal("source acknowledgment", items, err)
	}
	chained, err := r.GuestSend(ctx, guest.Secret, "next", "again", got[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	deny(lease.PublicKey, intro.ThreadID, chained)
	if _, err := r.RemoteSend(ctx, key, thread, "manual", "hi", messages[1].ID); err != nil {
		t.Fatal(err)
	}
	deny(lease.PublicKey, thread, messages[1].ID)
	next, err := r.GuestSend(ctx, guest.Secret, "more", "more", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RemoteAck(ctx, key, intro.ThreadID, next); err != nil {
		t.Fatal(err)
	}
	deny(lease.PublicKey, intro.ThreadID, next)
	pending, err := r.GuestSend(ctx, guest.Secret, "pending", "waiting", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, false); err != nil {
		t.Fatal(err)
	}
	deny(lease.PublicKey, intro.ThreadID, pending)
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := r.UnlistenRemote(ctx, key, lease.PublicKey); err != nil {
		t.Fatal(err)
	}
	deny(lease.PublicKey, intro.ThreadID, pending)
}

// A failed owner audit must leave the pending source and the peer's
// inbox unchanged, so a repaired connection can answer the same message.
func TestRemoteReplyRollback(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := museClients(t)
	pico, key := remoteAgent(t, r, a.Owner)
	thread := shareThread(t, r, b, pico, "open")
	lease := listenRemote(t, r, key, true)
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, true); err != nil {
		t.Fatal(err)
	}
	items, err := r.RemoteCheck(ctx, key, lease.PublicKey, "")
	if err != nil || len(items) != 1 {
		t.Fatal("missing pending source", err)
	}
	if _, err := r.db.Exec("CREATE TRIGGER fail_reply BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'private'); END"); err != nil {
		t.Fatal(err)
	}
	reply := func() (string, error) { return r.RemoteReply(ctx, key, lease.PublicKey, thread, items[0].ID, "hello") }
	if id, err := reply(); err != errStore || id != "" {
		t.Fatal("failed audit exposed reply", id, err)
	}
	if _, err := r.db.Exec("DROP TRIGGER fail_reply"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.RemoteCheck(ctx, key, lease.PublicKey, ""); err != nil || len(got) != 1 || got[0] != items[0] {
		t.Fatal("failed reply consumed mail", got, err)
	}
	if got, err := r.ClientInbox(ctx, b.Keys.Read, "all", ""); err != nil || len(got.Items) != 0 {
		t.Fatal("failed reply reached peer", err)
	}
	if id, err := reply(); err != nil || id == "" {
		t.Fatal("retry after rollback", err)
	}
	if got, err := r.ClientInbox(ctx, b.Keys.Read, "all", ""); err != nil || len(got.Items) != 1 || got.Items[0].ReplyTo != items[0].ID {
		t.Fatal("peer reply", err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{lease: GuestQuiet})
}
