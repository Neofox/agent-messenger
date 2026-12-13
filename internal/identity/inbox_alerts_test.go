package identity

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func checkInboxState(t *testing.T, r *Registry, recipient enrollment, direct, group int) string {
	t.Helper()
	counts, err := r.InboxCounts(t.Context(), recipient.Keys.Read)
	if err != nil || counts != (InboxCounts{Direct: direct, Group: group}) {
		t.Fatalf("counts %+v, %v, want %d direct and %d group", counts, err, direct, group)
	}
	signal, err := r.InboxSignal(t.Context(), recipient.Keys.Listen)
	if err != nil || signal.Pending != (direct+group > 0) {
		t.Fatalf("pending %v, %v for counts %+v", signal.Pending, err, counts)
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(signal.Cursor)
	if err != nil || len(raw) != 32 || len(signal.Cursor) != 43 {
		t.Fatal("invalid signal cursor")
	}
	return signal.Cursor
}

func TestInboxStateEmpty(t *testing.T) {
	r, a, b, _ := linkClients(t, true)
	cursor := checkInboxState(t, r, a, 0, 0)
	if cursor == checkInboxState(t, r, b, 0, 0) {
		t.Fatal("different listen credentials share an empty cursor")
	}
	counts, err := json.Marshal(InboxCounts{})
	if err != nil || string(counts) != `{"direct":0,"group":0}` {
		t.Fatal("empty counts must include both fields")
	}
	signal, err := json.Marshal(InboxSignal{Cursor: cursor})
	if err != nil || string(signal) != `{"pending":false,"cursor":"`+cursor+`"}` {
		t.Fatal("signal must expose only pending and cursor")
	}
}

// Reusing every client input in two isolated registries must not let a
// listener reproduce a cursor using only terminal-visible information.
func TestInboxStateBoundToOwner(t *testing.T) {
	keys := clientKeys()
	empty := func() string {
		t.Helper()
		r, owners, _ := profileRegistry(t)
		owner := owners[0]
		invite := mustInvite(t, r, owner, "reader")
		agent, err := r.ClaimClient(t.Context(), invite, address(owner.Handle, "reader"), digests(keys))
		if err != nil || r.ApproveClient(t.Context(), owner.Token, agent.ID, "household") != nil {
			t.Fatal("client setup failed")
		}
		return checkInboxState(t, r, enrollment{Owner: owner, Keys: keys, Agent: agent}, 0, 0)
	}
	if empty() == empty() {
		t.Fatal("same cursor across independent owners")
	}
}

func TestInboxStateDirectConsent(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	empty := checkInboxState(t, r, b, 0, 0)
	thread := startLink(t, r, a, b, "start")
	checkInboxState(t, r, b, 0, 0)
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != nil {
		t.Fatal(err)
	}
	if empty != checkInboxState(t, r, b, 0, 0) {
		t.Fatal("held note changed the signal")
	}
	if err := r.DecidePair(ctx, b.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	checkInboxState(t, r, a, 0, 0) // sent request and approval notice
	pending := checkInboxState(t, r, b, 1, 0)
	first := checkView(t, r, b, a, thread, "active", "", 1).Messages[0].ID
	if err := r.MarkOwnerRead(ctx, b.Owner.Token, thread, first); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "reply", "ok", first); err != nil {
		t.Fatal(err)
	}
	checkInboxState(t, r, a, 1, 0)
	if pending == empty || pending != checkInboxState(t, r, b, 1, 0) {
		t.Fatal("owner review or outgoing reply affected recipient signal")
	}
	if err := r.DecidePair(ctx, b.Owner.Token, thread, "disconnect"); err != nil {
		t.Fatal(err)
	}
	if empty != checkInboxState(t, r, b, 0, 0) {
		t.Fatal("disconnected delivery still affects signal")
	}
}

func TestInboxStateAcrossPagesAndRestart(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	thread := shareThread(t, r, a, b, "contact")
	g := activeGroup(t, r, a, b, c)
	var direct, group string
	for i := range 26 {
		var err error
		direct, err = r.SendDirect(ctx, a.Keys.Send, thread, "note"+strconv.Itoa(i), "private", "")
		if err != nil {
			t.Fatal(err)
		}
		group = postGroup(t, r, a, g, "post"+strconv.Itoa(i), "private", "")
	}
	before := checkInboxState(t, r, b, 27, 26)
	checkInboxState(t, r, a, 0, 0)
	checkInboxState(t, r, c, 0, 26)
	manageGroup(t, r, a, "markGroupRead", g.GroupID, group)
	if err := r.GroupAck(ctx, c.Keys.Read, g.GroupID, group); err != nil {
		t.Fatal(err)
	}
	if before != checkInboxState(t, r, b, 27, 26) {
		t.Fatal("another member or owner changed the signal")
	}
	if err := r.ClientAck(ctx, b.Keys.Read, thread, direct); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "replacement", "private", ""); err != nil {
		t.Fatal(err)
	}
	replaced := checkInboxState(t, r, b, 27, 26)
	if before == replaced {
		t.Fatal("equal-count direct replacement missed")
	}
	if err := r.GroupAck(ctx, b.Keys.Read, g.GroupID, group); err != nil {
		t.Fatal(err)
	}
	postGroup(t, r, a, g, "next", "private", "")
	after := checkInboxState(t, r, b, 27, 26)
	if after == replaced {
		t.Fatal("equal-count group replacement missed")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if after != checkInboxState(t, profile.reopen(t), b, 27, 26) {
		t.Fatal("restart changed the signal")
	}
}

func TestInboxStateMembership(t *testing.T) {
	r, a, b, c, _ := groupClients(t)
	g := activeGroup(t, r, a, b, c)
	postGroup(t, r, a, g, "before", "private", "")
	checkInboxState(t, r, c, 0, 1)
	manageGroup(t, r, a, "removeMember", g.GroupID, c.Agent.Address)
	empty := checkInboxState(t, r, c, 0, 0)
	postGroup(t, r, a, oneGroup(t, r, a), "during", "private", "")
	manageGroup(t, r, a, "addMember", g.GroupID, c.Agent.Address)
	if empty != checkInboxState(t, r, c, 0, 0) {
		t.Fatal("rejoin restored earlier posts")
	}
	postGroup(t, r, a, oneGroup(t, r, a), "after", "private", "")
	checkInboxState(t, r, c, 0, 1)
	checkInboxState(t, r, b, 0, 3)
	shareThread(t, r, a, b, "contact")
	checkInboxState(t, r, b, 1, 3)
	// Keep the underlying open rows, so this specifically exercises live project eligibility.
	if _, err := r.db.Exec("UPDATE projects SET paused=1 WHERE name='kite'"); err != nil {
		t.Fatal(err)
	}
	checkInboxState(t, r, b, 0, 0)
}

func TestInboxStateFileNotesAndRetention(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := shareThread(t, r, a, b, "contact")
	g := activeGroup(t, r, a, b)
	direct := mustShare(t, r, a, fileUpload(thread, "direct", []byte("private")))
	post := mustGroupShare(t, r, a, groupFile(g, "group", []byte("private")))
	before := checkInboxState(t, r, b, 2, 1)
	if err := r.Unshare(ctx, a.Keys.Send, thread, direct); err != nil {
		t.Fatal(err)
	}
	if err := r.GroupUnshare(ctx, a.Keys.Send, g.GroupID, post); err != nil {
		t.Fatal(err)
	}
	if before != checkInboxState(t, r, b, 2, 1) {
		t.Fatal("withdrawal changed a still-visible delivery")
	}
	deadline := r.now().Add(30 * 24 * time.Hour)
	r.now = func() time.Time { return deadline }
	signal, err := r.InboxSignal(ctx, b.Keys.Listen)
	if err != nil || signal.Pending || signal.Cursor == before {
		t.Fatal("signal retained expired deliveries", err)
	}
	checkInboxState(t, r, b, 0, 0)
}

func TestInboxStateCredentials(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, true)
	shareThread(t, r, a, b, "contact")
	before := checkInboxState(t, r, b, 1, 0)
	denyRead := func(key string) {
		t.Helper()
		if got, err := r.InboxCounts(ctx, key); err != ErrDenied || got != (InboxCounts{}) {
			t.Fatal("unauthorized counts", err)
		}
	}
	denyListen := func(key string) {
		t.Helper()
		if got, err := r.InboxSignal(ctx, key); err != ErrDenied || got != (InboxSignal{}) {
			t.Fatal("unauthorized signal", err)
		}
	}
	for _, key := range []string{"", b.Keys.Send, b.Owner.Token, before} {
		denyRead(key)
		denyListen(key)
	}
	denyRead(b.Keys.Listen)
	denyListen(b.Keys.Read)
	rotated, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "listen")
	if err != nil {
		t.Fatal(err)
	}
	denyListen(b.Keys.Listen)
	b.Keys.Listen = rotated
	after := checkInboxState(t, r, b, 1, 0)
	if before == after {
		t.Fatal("listen rotation reused cursor")
	}
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	denyRead(b.Keys.Read)
	if got, err := r.InboxSignal(ctx, rotated); err != nil || !got.Pending || got.Cursor != after {
		t.Fatal("read revocation affected listen", err)
	}
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "listen"); err != nil {
		t.Fatal(err)
	}
	denyListen(rotated)
	read, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.InboxCounts(ctx, read); err != nil || got != (InboxCounts{Direct: 1}) {
		t.Fatal("listen revocation affected read", err)
	}
	denyListen(rotated)
}

func TestInboxStateIDNamespaces(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := shareThread(t, r, a, b, "contact")
	direct := checkView(t, r, b, a, thread, "active", "", 1).Messages[0].ID
	before := checkInboxState(t, r, b, 1, 0)
	if err := r.ClientAck(ctx, b.Keys.Read, thread, direct); err != nil {
		t.Fatal(err)
	}
	group := activeGroup(t, r, a, b)
	post := postGroup(t, r, a, group, "post", "private", "")
	// Message IDs are unique within each table, so both can contain the same ID.
	if _, err := r.db.Exec("UPDATE group_messages SET id=? WHERE id=?", direct, post); err != nil {
		t.Fatal(err)
	}
	if before == checkInboxState(t, r, b, 0, 1) {
		t.Fatal("a group post reused the direct delivery's cursor")
	}
}

func TestInboxStateUnavailable(t *testing.T) {
	r, a, b, _ := linkClients(t, true)
	shareThread(t, r, a, b, "contact")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if counts, err := r.InboxCounts(t.Context(), b.Keys.Read); err != errStore || counts != (InboxCounts{}) {
		t.Fatal("closed registry returned an inbox summary", err)
	}
	if signal, err := r.InboxSignal(t.Context(), b.Keys.Listen); err != errStore || signal != (InboxSignal{}) {
		t.Fatal("closed registry returned a signal", err)
	}
}
