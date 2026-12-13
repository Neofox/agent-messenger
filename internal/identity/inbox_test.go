package identity

import (
	"slices"
	"strconv"
	"testing"
)

func checkInboxPage(t *testing.T, r *Registry, recipient enrollment, after string, want []ClientMessage, next string, remaining int) {
	t.Helper()
	got, err := r.ClientInbox(t.Context(), recipient.Keys.Read, after)
	if err != nil || got.Items == nil || len(got.Items) != len(want) || got.Next != next || got.Remaining != remaining {
		t.Fatalf("inbox after %q: got %d items, next %q, remaining %d, err %v; want %d, %q, %d", after, len(got.Items), got.Next, got.Remaining, err, len(want), next, remaining)
	}
	for i, item := range got.Items {
		if item != want[i] {
			t.Fatalf("inbox item %d after %q: got %+v, want %+v", i, after, item, want[i])
		}
	}
}

func denyInboxAfter(t *testing.T, r *Registry, readKey, after string) {
	t.Helper()
	got, err := r.ClientInbox(t.Context(), readKey, after)
	if err != ErrDenied || got.Items != nil || got.Next != "" || got.Remaining != 0 {
		t.Fatal("unauthorized inbox page", err)
	}
}

func TestClientInboxPages(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	checkInboxPage(t, r, a, "", nil, "", 0)
	senders := []enrollment{b, approvedClient(t, r, b.Owner, "other")}
	var want []ClientMessage
	for _, sender := range senders {
		thread := releaseLink(t, r, sender, a, "first")
		if err := r.DecidePair(ctx, a.Owner.Token, thread, "accept"); err != nil {
			t.Fatal(err)
		}
		first := checkView(t, r, a, sender, thread, "active", "", 1).Messages[0]
		want = append(want, ClientMessage{ThreadID: thread, ID: first.ID, From: sender.Agent.Address, At: r.now()})
	}
	sendUntil := func(n int) {
		t.Helper()
		for len(want) < n {
			i := len(want) % len(senders)
			sender, thread := senders[i], want[i].ThreadID
			id, err := r.SendDirect(ctx, sender.Keys.Send, thread, strconv.Itoa(len(want)), "private", "")
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, ClientMessage{ThreadID: thread, ID: id, From: sender.Agent.Address, At: r.now()})
		}
	}
	// Both links share one commit order, even when every timestamp is identical.
	sendUntil(25)
	// Neither an outgoing reply nor another agent's queue creates a next page.
	if _, err := r.SendDirect(ctx, a.Keys.Send, want[0].ThreadID, "reply", "private", want[0].ID); err != nil {
		t.Fatal(err)
	}
	other := approvedClient(t, r, a.Owner, "other")
	unrelated := releaseLink(t, r, b, other, "unrelated")
	if err := r.DecidePair(ctx, other.Owner.Token, unrelated, "accept"); err != nil {
		t.Fatal(err)
	}
	checkInboxPage(t, r, a, "", want, "", 0)
	sendUntil(26)
	checkInboxPage(t, r, a, "", want[:25], want[24].ID, 1)
	checkInboxPage(t, r, a, want[24].ID, want[25:], "", 0)
	checkInboxPage(t, r, a, want[25].ID, nil, "", 0)

	sendUntil(52)
	checkInboxPage(t, r, a, "", want[:25], want[24].ID, 27)
	checkInboxPage(t, r, a, want[24].ID, want[25:50], want[49].ID, 2)
	checkInboxPage(t, r, a, want[49].ID, want[50:], "", 0)
	if m, err := r.ClientRead(ctx, a.Keys.Read, want[51].ThreadID, want[51].ID); err != nil || m.Body != "private" {
		t.Fatal("could not read beyond first page", err)
	}

	// Another consumer can clear the anchor and later work between requests.
	for _, i := range []int{24, 26} {
		if err := r.ClientAck(ctx, a.Keys.Read, want[i].ThreadID, want[i].ID); err != nil {
			t.Fatal(err)
		}
	}
	sendUntil(53)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	checkInboxPage(t, r, a, want[24].ID, slices.Concat(want[25:26], want[27:51]), want[50].ID, 2)
	checkInboxPage(t, r, a, want[50].ID, want[51:], "", 0)
	checkInboxPage(t, r, a, "", slices.Concat(want[:24], want[25:26]), want[25].ID, 26)
}

func TestClientInboxLateApproval(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	other := approvedClient(t, r, b.Owner, "other")
	held := releaseLink(t, r, other, a, "held")
	thread := releaseLink(t, r, b, a, "first")
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	first := checkView(t, r, a, b, thread, "active", "", 1).Messages[0]
	anchor := ClientMessage{ThreadID: thread, ID: first.ID, From: b.Agent.Address, At: r.now()}
	checkInboxPage(t, r, a, "", []ClientMessage{anchor}, "", 0)
	if err := r.DecidePair(ctx, a.Owner.Token, held, "accept"); err != nil {
		t.Fatal(err)
	}
	late := checkView(t, r, a, other, held, "active", "", 1).Messages[0]
	checkInboxPage(t, r, a, anchor.ID, nil, "", 0)
	checkInboxPage(t, r, a, "", []ClientMessage{
		{ThreadID: held, ID: late.ID, From: other.Agent.Address, At: r.now()},
		anchor,
	}, "", 0)
}
