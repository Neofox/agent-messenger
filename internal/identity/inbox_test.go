package identity

import (
	"slices"
	"strconv"
	"testing"
)

func checkInboxPage(t *testing.T, r *Registry, recipient enrollment, view, after string, want []ClientMessage, next string, remaining int) {
	t.Helper()
	got, err := r.ClientInbox(t.Context(), recipient.Keys.Read, view, after)
	if err != nil || got.Items == nil || len(got.Items) != len(want) || got.Next != next || got.Remaining != remaining {
		t.Fatalf("inbox %q after %q: got %d items, next %q, remaining %d, err %v; want %d, %q, %d", view, after, len(got.Items), got.Next, got.Remaining, err, len(want), next, remaining)
	}
	for i, item := range got.Items {
		if item != want[i] {
			t.Fatalf("inbox item %d after %q: got %+v, want %+v", i, after, item, want[i])
		}
	}
}

func denyInboxAfter(t *testing.T, r *Registry, readKey, view, after string) {
	t.Helper()
	got, err := r.ClientInbox(t.Context(), readKey, view, after)
	if err != ErrDenied || got.Items != nil || got.Next != "" || got.Remaining != 0 {
		t.Fatal("unauthorized inbox page", err)
	}
}

func TestClientInboxPages(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	checkInboxPage(t, r, a, "all", "", nil, "", 0)
	senders := []enrollment{b, approvedClient(t, r, b.Owner, "other")}
	var want []ClientMessage
	for _, sender := range senders {
		thread := releaseLink(t, r, sender, a, "first")
		if err := r.DecidePair(ctx, a.Owner.Token, thread, "accept"); err != nil {
			t.Fatal(err)
		}
		first := checkView(t, r, a, sender, thread, "active", "", 1).Messages[0]
		want = append(want, ClientMessage{ThreadID: thread, ID: first.ID, From: sender.Agent.Address, At: r.now(), Type: "message", Kind: "request", Origin: "trusted"})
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
			want = append(want, ClientMessage{ThreadID: thread, ID: id, From: sender.Agent.Address, At: r.now(), Type: "message", Kind: "note", Origin: "trusted"})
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
	checkInboxPage(t, r, a, "all", "", want, "", 0)
	sendUntil(26)
	checkInboxPage(t, r, a, "all", "", want[:25], want[24].ID, 1)
	checkInboxPage(t, r, a, "all", want[24].ID, want[25:], "", 0)
	checkInboxPage(t, r, a, "all", want[25].ID, nil, "", 0)

	sendUntil(52)
	checkInboxPage(t, r, a, "all", "", want[:25], want[24].ID, 27)
	checkInboxPage(t, r, a, "all", want[24].ID, want[25:50], want[49].ID, 2)
	checkInboxPage(t, r, a, "all", want[49].ID, want[50:], "", 0)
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
	checkInboxPage(t, r, a, "all", want[24].ID, slices.Concat(want[25:26], want[27:51]), want[50].ID, 2)
	checkInboxPage(t, r, a, "all", want[50].ID, want[51:], "", 0)
	checkInboxPage(t, r, a, "all", "", slices.Concat(want[:24], want[25:26]), want[25].ID, 26)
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
	anchor := ClientMessage{ThreadID: thread, ID: first.ID, From: b.Agent.Address, At: r.now(), Type: "message", Kind: "request", Origin: "trusted"}
	checkInboxPage(t, r, a, "all", "", []ClientMessage{anchor}, "", 0)
	if err := r.DecidePair(ctx, a.Owner.Token, held, "accept"); err != nil {
		t.Fatal(err)
	}
	late := checkView(t, r, a, other, held, "active", "", 1).Messages[0]
	checkInboxPage(t, r, a, "all", anchor.ID, nil, "", 0)
	checkInboxPage(t, r, a, "all", "", []ClientMessage{
		{ThreadID: held, ID: late.ID, From: other.Agent.Address, At: r.now(), Type: "message", Kind: "request", Origin: "trusted"},
		anchor,
	}, "", 0)
}

func TestClientInboxViews(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	peer := approvedClient(t, r, a.Owner, "system")
	own := releaseLink(t, r, peer, a, "own")
	shared := releaseLink(t, r, b, a, "shared")
	if err := r.DecidePair(ctx, a.Owner.Token, shared, "accept"); err != nil {
		t.Fatal(err)
	}
	local := checkView(t, r, a, peer, own, "active", "", 1).Messages[0].ID
	remote := checkView(t, r, a, b, shared, "active", "", 1).Messages[0].ID
	requests := []ClientMessage{
		{ThreadID: own, ID: local, From: peer.Agent.Address, At: r.now(), Type: "message", Kind: "request", Origin: "internal"},
		{ThreadID: shared, ID: remote, From: b.Agent.Address, At: r.now(), Type: "message", Kind: "request", Origin: "trusted"},
	}
	// The same body and sender can produce different kinds. Replies can
	// reference the sender's own opening, even when newer messages exist.
	var replies, notes []ClientMessage
	for i := range 26 {
		key := strconv.Itoa(i)
		note, err := r.SendDirect(ctx, b.Keys.Send, shared, key, firstNote, "")
		if err != nil {
			t.Fatal(err)
		}
		reply, err := r.SendDirect(ctx, peer.Keys.Send, own, key, firstNote, local)
		if err != nil {
			t.Fatal(err)
		}
		notes = append(notes, ClientMessage{ThreadID: shared, ID: note, From: b.Agent.Address, At: r.now(), Type: "message", Kind: "note", Origin: "trusted"})
		replies = append(replies, ClientMessage{ThreadID: own, ID: reply, From: peer.Agent.Address, At: r.now(), Type: "message", Kind: "reply", Origin: "internal", ReplyTo: local})
	}
	checkInboxPage(t, r, a, "requests", "", requests, "", 0)
	checkInboxPage(t, r, a, "replies", "", replies[:25], replies[24].ID, 1)
	checkInboxPage(t, r, a, "notes", "", notes[:25], notes[24].ID, 1)
	checkInboxPage(t, r, a, "internal", "", slices.Concat(requests[:1], replies[:24]), replies[23].ID, 2)
	checkInboxPage(t, r, a, "trusted", remote, notes[:25], notes[24].ID, 1)
	for _, m := range []ClientMessage{requests[0], requests[1], notes[25], replies[24]} {
		m.Body = firstNote
		if got, err := r.ClientRead(ctx, a.Keys.Read, m.ThreadID, m.ID); err != nil || got != m {
			t.Fatalf("exact read returned %+v, %v, want %+v", got, err, m)
		}
	}
	if err := r.ClientAck(ctx, a.Keys.Read, own, replies[24].ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	for _, view := range []string{"internal", "replies"} {
		checkInboxPage(t, r, a, view, replies[24].ID, replies[25:], "", 0)
		checkInboxPage(t, r, a, view, replies[23].ID, replies[25:], "", 0)
	}
	checkInboxPage(t, r, a, "replies", "", slices.Concat(replies[:24], replies[25:]), "", 0)
	checkInboxPage(t, r, a, "all", replies[23].ID, []ClientMessage{notes[24], notes[25], replies[25]}, "", 0)
	for _, view := range []string{"notes", "requests", "trusted"} {
		denyInboxAfter(t, r, a.Keys.Read, view, replies[24].ID)
	}
}

func TestClientInboxDeniesInvalidViews(t *testing.T) {
	r, a, _, _ := linkClients(t, true)
	for _, view := range []string{"", "system", "request", "Notes", "all ", "other"} {
		denyInboxAfter(t, r, a.Keys.Read, view, "")
	}
}

func checkNotices(t *testing.T, r *Registry, viewer enrollment, after string, want []ContactNotice, next string, remaining int) {
	t.Helper()
	got, err := r.ClientNotices(t.Context(), viewer.Keys.Read, after)
	if err != nil || got.Items == nil || len(got.Items) != len(want) || got.Next != next || got.Remaining != remaining {
		t.Fatalf("notices after %q: got %d items, next %q, remaining %d, err %v; want %d, %q, %d", after, len(got.Items), got.Next, got.Remaining, err, len(want), next, remaining)
	}
	for i, notice := range got.Items {
		if notice != want[i] {
			t.Fatalf("notice %d after %q: got %+v, want %+v", i, after, notice, want[i])
		}
	}
}

func denyNotices(t *testing.T, r *Registry, key, after string) {
	t.Helper()
	got, err := r.ClientNotices(t.Context(), key, after)
	if err != ErrDenied || got.Items != nil || got.Next != "" || got.Remaining != 0 {
		t.Fatalf("unauthorized notice page after %q: %+v, %v", after, got, err)
	}
}

func TestClientNoticesLiveApprovals(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := startLink(t, r, a, b, "first")
	var first string
	if err := r.db.QueryRow("SELECT id FROM direct_messages WHERE thread_id=?", thread).Scan(&first); err != nil {
		t.Fatal(err)
	}
	held := func() {
		t.Helper()
		checkNotices(t, r, a, "", nil, "", 0)
		denyNotices(t, r, a.Keys.Read, thread)
		checkInboxPage(t, r, b, "requests", "", nil, "", 0)
		denyInboxAfter(t, r, b.Keys.Read, "trusted", first)
	}
	held()
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != nil {
		t.Fatal(err)
	}
	held()
	if err := r.DecidePair(ctx, b.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	want := []ContactNotice{{ThreadID: thread, Peer: b.Agent.Address}}
	checkNotices(t, r, a, "", want, "", 0)
	checkNotices(t, r, a, thread, nil, "", 0)
	checkNotices(t, r, b, "", nil, "", 0)
	denyNotices(t, r, b.Keys.Read, thread)
	denyNotices(t, r, a.Keys.Read, first)
	denyNotices(t, r, a.Keys.Send, "")
	denyNotices(t, r, a.Keys.Listen, thread)
	denyInboxAfter(t, r, b.Keys.Read, "requests", thread)
	checkInboxPage(t, r, a, "all", "", nil, "", 0)
	if err := r.ClientAck(ctx, b.Keys.Read, thread, first); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	checkNotices(t, r, a, "", want, "", 0)
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	denyNotices(t, r, a.Keys.Read, "")
	denyNotices(t, r, a.Keys.Read, thread)
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	denyInboxAfter(t, r, b.Keys.Read, "requests", first)
}

func TestClientNoticePages(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	late := releaseLink(t, r, a, b, "late")
	declined := releaseLink(t, r, a, approvedClient(t, r, b.Owner, "system"), "declined")
	if err := r.DecidePair(ctx, b.Owner.Token, declined, "decline"); err != nil {
		t.Fatal(err)
	}
	startLink(t, r, a, approvedClient(t, r, a.Owner, "pending"), "pending")
	var want []ContactNotice
	for i := range 26 {
		name := "peer" + strconv.Itoa(i)
		peer := approvedClient(t, r, a.Owner, name)
		thread := releaseLink(t, r, a, peer, name)
		want = append(want, ContactNotice{ThreadID: thread, Peer: peer.Agent.Address})
	}
	// Later traffic must neither duplicate nor reorder a receipt.
	if _, err := r.SendDirect(ctx, a.Keys.Send, want[0].ThreadID, "followup", firstNote, ""); err != nil {
		t.Fatal(err)
	}
	checkNotices(t, r, a, "", want[:25], want[24].ThreadID, 1)
	if err := r.DecidePair(ctx, b.Owner.Token, late, "accept"); err != nil {
		t.Fatal(err)
	}
	checkNotices(t, r, a, want[24].ThreadID, want[25:], "", 0)
	checkNotices(t, r, a, "", slices.Concat([]ContactNotice{{ThreadID: late, Peer: b.Agent.Address}}, want[:24]), want[23].ThreadID, 2)
	denyNotices(t, r, a.Keys.Read, declined)
	if err := r.DecidePair(ctx, a.Owner.Token, want[24].ThreadID, "disconnect"); err != nil {
		t.Fatal(err)
	}
	denyNotices(t, r, a.Keys.Read, want[24].ThreadID)
	checkNotices(t, r, a, want[23].ThreadID, want[25:], "", 0)
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	denyNotices(t, r, a.Keys.Read, late)
	checkNotices(t, r, a, "", slices.Concat(want[:24], want[25:]), "", 0)
}
