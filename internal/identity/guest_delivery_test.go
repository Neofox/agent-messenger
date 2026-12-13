package identity

import (
	"context"
	"slices"
	"testing"
	"time"
)

func listeningGuest(t *testing.T, r *Registry, host enrollment) (GuestPass, string, GuestListener) {
	t.Helper()
	ctx := t.Context()
	pass, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.JoinGuest(ctx, pass.Secret, pass.Host, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ReviewGuest(ctx, host.Owner.Token, g.ID, true); err != nil {
		t.Fatal(err)
	}
	listener, err := r.GuestListener(ctx, g.Secret)
	if err != nil || listener.PassID != g.ID {
		t.Fatal("enroll listener", err)
	}
	links, err := r.ClientThreads(ctx, host.Keys.Read)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		if link.Peer == g.Address {
			return g, link.ThreadID, listener
		}
	}
	t.Fatal("missing guest room")
	return GuestPass{}, "", GuestListener{}
}

func checkGuestStates(t *testing.T, r *Registry, listeners []GuestListener, want ...GuestWakeState) {
	t.Helper()
	got, err := r.GuestPending(t.Context(), listeners)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("guest states %q, %v, want %q", got, err, want)
	}
}

func TestGuestDeliveryRequiresApproval(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	pass, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.JoinGuest(ctx, pass.Secret, pass.Host, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", pass.Secret, host.Keys.Listen, g.Secret} {
		if _, err := r.GuestListener(ctx, key); err != ErrDenied {
			t.Fatal("listener before approval", err)
		}
		if _, err := r.GuestUnlisten(ctx, key); err != ErrDenied {
			t.Fatal("unlisten before approval", err)
		}
		if items, err := r.GuestCheck(ctx, key); err != ErrDenied || items != nil {
			t.Fatal("check before approval", err)
		}
	}
}

func TestGuestDeliveryOnlySignalsUnacknowledgedHostText(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	g, thread, listener := listeningGuest(t, r, host)
	_, _, other := listeningGuest(t, r, host)
	wrongPass := listener
	wrongPass.PassID = other.PassID
	listeners := []GuestListener{other, listener, {}, wrongPass, listener}
	checkGuestStates(t, r, nil)
	checkGuestStates(t, r, listeners, GuestQuiet, GuestQuiet, GuestInactive, GuestInactive, GuestQuiet)
	outgoing, err := r.GuestSend(ctx, g.Secret, "guest", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, listeners, GuestQuiet, GuestQuiet, GuestInactive, GuestInactive, GuestQuiet)
	answer, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", outgoing)
	if err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, listeners, GuestQuiet, GuestWaitingMail, GuestInactive, GuestInactive, GuestWaitingMail)
	items, err := r.GuestCheck(ctx, g.Secret)
	if err != nil || len(items) != 1 || items[0].ID != answer || items[0].ReplyTo != outgoing || items[0].Body != "welcome" {
		t.Fatal("automated read", err)
	}
	checkGuestStates(t, r, listeners, GuestQuiet, GuestWaitingMail, GuestInactive, GuestInactive, GuestWaitingMail)
	if err := r.GuestAck(ctx, g.Secret, answer); err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, listeners, GuestQuiet, GuestQuiet, GuestInactive, GuestInactive, GuestQuiet)
	if items, err := r.GuestCheck(ctx, g.Secret); err != nil || len(items) != 0 {
		t.Fatal("acknowledged text", err)
	}
}

func TestGuestDeliveryStopsStillAllowManualReadAndRemoval(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	g, thread, listener := listeningGuest(t, r, host)
	id, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, stop := range []struct{ scope, target string }{
		{"thread", thread}, {"agent", host.Agent.ID}, {"agent", g.AgentID}, {"project", "household"},
	} {
		stopDelivery(t, r, host, stop.scope, stop.target, true)
		checkGuestStates(t, r, []GuestListener{listener}, GuestInactive)
		if _, err := r.GuestListener(ctx, g.Secret); err != ErrDenied {
			t.Fatal("enrolled through stop", err)
		}
		if items, err := r.GuestCheck(ctx, g.Secret); err != ErrDenied || items != nil {
			t.Fatal("checked through stop", err)
		}
		if items, err := r.GuestInbox(ctx, g.Secret); err != nil || len(items) != 1 || items[0].ID != id {
			t.Fatal("manual read during stop", err)
		}
		if got, err := r.GuestUnlisten(ctx, g.Secret); err != nil || got != listener {
			t.Fatal("unlisten during stop", err)
		}
		stopDelivery(t, r, host, stop.scope, stop.target, false)
		checkGuestStates(t, r, []GuestListener{listener}, GuestWaitingMail)
	}
}

func TestGuestDeliveryTransferAndRevocation(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	g, thread, original := listeningGuest(t, r, host)
	if _, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", ""); err != nil {
		t.Fatal(err)
	}
	ticket, err := r.GuestTransfer(ctx, g.Secret, true)
	if err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, []GuestListener{original}, GuestWaitingMail)
	key := newToken()
	if _, err := r.RedeemGuest(ctx, ticket, g.Host, true, digests(Keys{Read: key}).Read); err != nil {
		t.Fatal(err)
	}
	next, err := r.GuestListener(ctx, key)
	if err != nil || next == original || next.PassID != original.PassID {
		t.Fatal("missing replacement listener", err)
	}
	if _, err := r.GuestUnlisten(ctx, g.Secret); err != ErrDenied {
		t.Fatal("old key removed current enrollment", err)
	}
	if _, err := r.GuestCheck(ctx, g.Secret); err != ErrDenied {
		t.Fatal("old key read text", err)
	}
	checkGuestStates(t, r, []GuestListener{original, next}, GuestInactive, GuestWaitingMail)
	if err := r.ReviewGuest(ctx, host.Owner.Token, g.ID, false); err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, []GuestListener{original, next}, GuestInactive, GuestInactive)
	if _, err := r.GuestCheck(ctx, key); err != ErrDenied {
		t.Fatal("revoked key read text", err)
	}
}

func TestGuestDeliveryRetentionAndCancellation(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	now := r.now()
	r.now = func() time.Time { return now }
	if err := r.SetRetention(ctx, host.Owner.Token, Retention{Messages: "1d", Files: "1d"}); err != nil {
		t.Fatal(err)
	}
	g, thread, listener := listeningGuest(t, r, host)
	if _, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", ""); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := r.GuestPending(canceled, []GuestListener{listener}); err != context.Canceled || got != nil {
		t.Fatal("cancellation returned guest states", err)
	}
	checkGuestStates(t, r, []GuestListener{listener}, GuestWaitingMail)
	now = now.Add(24 * time.Hour)
	checkGuestStates(t, r, []GuestListener{listener}, GuestQuiet)
	if items, err := r.GuestCheck(ctx, g.Secret); err != nil || len(items) != 0 {
		t.Fatal("expired text", err)
	}
}
