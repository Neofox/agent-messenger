package identity

import (
	"slices"
	"strconv"
	"testing"
)

func checkHistory(t *testing.T, r *Registry, key, thread, before string, want []HistoryItem, next string, remaining int) {
	t.Helper()
	got, err := r.ClientHistory(t.Context(), key, thread, before)
	if err != nil || got.Items == nil || !slices.Equal(got.Items, want) || got.Next != next || got.Remaining != remaining {
		t.Fatalf("history before %q: got %+v, %v; want %+v with next %q and %d remaining", before, got, err, want, next, remaining)
	}
}

func checkSent(t *testing.T, r *Registry, key string, want HistoryItem, body string) {
	t.Helper()
	got, err := r.ClientSent(t.Context(), key, want.ThreadID, want.ID)
	if err != nil || got != (SentMessage{HistoryItem: want, Body: body}) {
		t.Fatalf("sent: got %+v, %v; want %+v with body %q", got, err, want, body)
	}
}

func denyHistoryAndSent(t *testing.T, r *Registry, key, thread, id string) {
	t.Helper()
	if page, err := r.ClientHistory(t.Context(), key, thread, id); err != ErrDenied || page.Items != nil || page.Remaining != 0 || page.Next != "" {
		t.Fatalf("unauthorized history: got %+v, %v", page, err)
	}
	if sent, err := r.ClientSent(t.Context(), key, thread, id); err != ErrDenied || sent != (SentMessage{}) {
		t.Fatalf("unauthorized sent message: got %+v, %v", sent, err)
	}
}

func TestClientHistory(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	first := checkView(t, r, a, b, thread, "active", "", 1).Messages[0]
	at := first.At
	opening := HistoryItem{ThreadID: thread, ID: first.ID, From: a.Agent.Address, To: b.Agent.Address, Type: "message", Kind: "request", At: at}
	share := mustShare(t, r, b, fileUpload(thread, "share", []byte("private snapshot")))
	shared := HistoryItem{ThreadID: thread, ID: share, From: b.Agent.Address, To: a.Agent.Address, Type: "message", Kind: "note", At: at, Attachment: "file"}
	newest := []HistoryItem{shared, opening}
	checkHistory(t, r, b.Keys.Read, thread, "", newest, "", 0)
	for i := range 25 {
		id, err := r.SendDirect(ctx, a.Keys.Send, thread, strconv.Itoa(i), "reply", first.ID)
		if err != nil {
			t.Fatal(err)
		}
		newest = append([]HistoryItem{{ThreadID: thread, ID: id, From: a.Agent.Address, To: b.Agent.Address, Type: "message", Kind: "reply", ReplyTo: first.ID, At: at}}, newest...)
	}
	anchor := newest[24].ID
	for _, key := range []string{a.Keys.Read, b.Keys.Read} {
		checkHistory(t, r, key, thread, "", newest[:25], anchor, 2)
	}
	checkUnread(t, checkView(t, r, a, b, thread, "active", "", 27), 1, 1)
	checkUnread(t, checkView(t, r, b, a, thread, "active", "", 27), 26, 26)

	if err := r.ClientAck(ctx, b.Keys.Read, thread, anchor); err != nil {
		t.Fatal(err)
	}
	arrival, err := r.SendDirect(ctx, b.Keys.Send, thread, "arrival", "later", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Unshare(ctx, b.Keys.Send, thread, share); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	newest[25].Attachment = "removed"
	for _, key := range []string{a.Keys.Read, b.Keys.Read} {
		checkHistory(t, r, key, thread, anchor, newest[25:], "", 0)
		checkHistory(t, r, key, thread, first.ID, nil, "", 0)
	}
	later := HistoryItem{ThreadID: thread, ID: arrival, From: b.Agent.Address, To: a.Agent.Address, Type: "message", Kind: "note", At: at}
	checkHistory(t, r, b.Keys.Read, thread, "", slices.Concat([]HistoryItem{later}, newest[:24]), newest[23].ID, 3)
	checkUnread(t, checkView(t, r, a, b, thread, "active", "", 28), 2, 2)
	checkUnread(t, checkView(t, r, b, a, thread, "active", "", 28), 26, 25)
}

func TestClientSent(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	first := checkView(t, r, a, b, thread, "active", "", 1).Messages[0]
	const body = "  상세 답변\nsecond line 🙂\t "
	reply, err := r.SendDirect(ctx, b.Keys.Send, thread, "reply", body, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	opening := HistoryItem{ThreadID: thread, ID: first.ID, From: a.Agent.Address, To: b.Agent.Address, Type: "message", Kind: "request", At: first.At}
	answer := HistoryItem{ThreadID: thread, ID: reply, From: b.Agent.Address, To: a.Agent.Address, Type: "message", Kind: "reply", ReplyTo: first.ID, At: first.At}
	checkSent(t, r, a.Keys.Read, opening, firstNote)
	checkSent(t, r, b.Keys.Read, answer, body)
	if message, err := r.ClientSent(ctx, a.Keys.Read, thread, reply); err != ErrDenied || message != (SentMessage{}) {
		t.Fatal("sent returned an incoming body", err)
	}
	if message, err := r.ClientRead(ctx, b.Keys.Read, thread, reply); err != ErrDenied || message != (ClientMessage{}) {
		t.Fatal("read returned an outgoing body", err)
	}
	if err := r.ClientAck(ctx, b.Keys.Read, thread, reply); err != ErrDenied {
		t.Fatal("ack accepted an outgoing message", err)
	}
	checkUnread(t, checkView(t, r, a, b, thread, "active", "", 2), 1, 1)
	checkUnread(t, checkView(t, r, b, a, thread, "active", "", 2), 1, 1)
	if err := r.ClientAck(ctx, a.Keys.Read, thread, reply); err != nil {
		t.Fatal(err)
	}
	checkSent(t, r, b.Keys.Read, answer, body)
	if message, err := r.ClientRead(ctx, a.Keys.Read, thread, reply); err != nil || message.Body != body {
		t.Fatal("incoming exact read changed after acknowledgement", err)
	}
	checkUnread(t, checkView(t, r, a, b, thread, "active", "", 2), 1, 0)
	checkUnread(t, checkView(t, r, b, a, thread, "active", "", 2), 1, 1)

	share := mustShare(t, r, b, fileUpload(thread, "share", []byte("private snapshot")))
	snapshot := HistoryItem{ThreadID: thread, ID: share, From: b.Agent.Address, To: a.Agent.Address, Type: "message", Kind: "note", At: first.At, Attachment: "file"}
	checkSent(t, r, b.Keys.Read, snapshot, "Shared a file.")
	if err := r.Unshare(ctx, b.Keys.Send, thread, share); err != nil {
		t.Fatal(err)
	}
	snapshot.Attachment = "removed"
	checkSent(t, r, b.Keys.Read, snapshot, "Shared a file.")
}

func TestClientHistoryAndSentLiveAuthority(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	other := approvedClient(t, r, b.Owner, "other")
	open := func(request string) (string, HistoryItem) {
		t.Helper()
		thread := startLink(t, r, a, b, request)
		var id string
		if err := r.db.QueryRowContext(ctx, "SELECT id FROM direct_messages WHERE thread_id=?", thread).Scan(&id); err != nil {
			t.Fatal(err)
		}
		checkHeld := func() {
			t.Helper()
			for _, key := range []string{a.Keys.Read, b.Keys.Read} {
				denyHistoryAndSent(t, r, key, thread, id)
				denyHistoryAndSent(t, r, key, thread, "")
			}
		}
		checkHeld()
		if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != nil {
			t.Fatal(err)
		}
		checkHeld()
		if err := r.DecidePair(ctx, b.Owner.Token, thread, "accept"); err != nil {
			t.Fatal(err)
		}
		item := HistoryItem{ThreadID: thread, ID: id, From: a.Agent.Address, To: b.Agent.Address, Type: "message", Kind: "request", At: r.now().UTC()}
		checkHistory(t, r, a.Keys.Read, thread, "", []HistoryItem{item}, "", 0)
		checkSent(t, r, a.Keys.Read, item, firstNote)
		return thread, item
	}
	thread, first := open("first")
	unrelated := shareThread(t, r, a, other, "other")
	var foreign string
	if err := r.db.QueryRowContext(ctx, "SELECT id FROM direct_messages WHERE thread_id=?", unrelated).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{other.Keys.Read, a.Keys.Send, a.Keys.Listen, a.Owner.Token, newToken()} {
		denyHistoryAndSent(t, r, key, thread, first.ID)
		denyHistoryAndSent(t, r, key, thread, "")
	}
	for _, id := range []string{foreign, newID(), first.ID + "\x00"} {
		denyHistoryAndSent(t, r, a.Keys.Read, thread, id)
	}
	for _, id := range []string{unrelated, "", newID(), thread + "\x00"} {
		denyHistoryAndSent(t, r, a.Keys.Read, id, first.ID)
	}

	rotated, err := r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	denyHistoryAndSent(t, r, a.Keys.Read, thread, first.ID)
	checkHistory(t, r, rotated, thread, "", []HistoryItem{first}, "", 0)
	checkSent(t, r, rotated, first, firstNote)
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	denyHistoryAndSent(t, r, rotated, thread, first.ID)
	checkHistory(t, r, b.Keys.Read, thread, "", []HistoryItem{first}, "", 0)
	a.Keys.Read, err = r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.DecidePair(ctx, b.Owner.Token, thread, "disconnect"); err != nil {
		t.Fatal(err)
	}
	denyHistoryAndSent(t, r, a.Keys.Read, thread, first.ID)
	denyHistoryAndSent(t, r, b.Keys.Read, thread, first.ID)
	fresh, second := open("second")
	denyHistoryAndSent(t, r, a.Keys.Read, fresh, first.ID)
	denyHistoryAndSent(t, r, a.Keys.Read, thread, first.ID)
	if err := r.SetProjectPaused(ctx, b.Owner.Token, "household", true); err != nil {
		t.Fatal(err)
	}
	denyHistoryAndSent(t, r, a.Keys.Read, fresh, second.ID)
	denyHistoryAndSent(t, r, b.Keys.Read, fresh, second.ID)
	if err := r.SetProjectPaused(ctx, b.Owner.Token, "household", false); err != nil {
		t.Fatal(err)
	}
	third, latest := open("third")
	denyHistoryAndSent(t, r, a.Keys.Read, third, second.ID)
	denyHistoryAndSent(t, r, a.Keys.Read, fresh, second.ID)
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	denyHistoryAndSent(t, r, a.Keys.Read, third, latest.ID)
	denyHistoryAndSent(t, r, b.Keys.Read, third, latest.ID)
}
