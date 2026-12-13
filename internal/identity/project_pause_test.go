package identity

import (
	"slices"
	"testing"
)

func TestProjectPauseClosesOpenLinks(t *testing.T) {
	ctx := t.Context()
	r, alex, sam, path := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	a := approvedClient(t, r, alex.Owner, "writer")
	b := approvedClient(t, r, sam.Owner, "reviewer")
	other := approvedClient(t, r, alex.Owner, "other")
	active := startLink(t, r, a, b, "first")
	if r.DecidePair(ctx, a.Owner.Token, active, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, active, "accept") != nil {
		t.Fatal("consent")
	}
	first := expectReview(t, r, b, a, active, "active").Messages[0].ID
	if r.ClientAck(ctx, b.Keys.Read, active, first) != nil || r.MarkOwnerRead(ctx, b.Owner.Token, active, first) != nil {
		t.Fatal("mark read")
	}
	msg, err := r.SendDirect(ctx, b.Keys.Send, active, "reply", "queued", "")
	if err != nil {
		t.Fatal(err)
	}
	released := startLink(t, r, b, other, "released")
	if err := r.DecidePair(ctx, b.Owner.Token, released, "allow"); err != nil {
		t.Fatal(err)
	}
	legacy := request(t, r, sam, a, "legacy")
	unrelated := request(t, r, alex, sam, "muses")
	if err := r.SetProjectPaused(ctx, alex.Owner.Token, "household", true); err != nil {
		t.Fatal(err)
	}
	next := approvedClient(t, r, alex.Owner, "next")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	var marks int
	if err := r.db.QueryRow(`SELECT count(*) FROM owner_reads r
		JOIN direct_messages m ON m.sequence=r.through_sequence AND m.thread_id=r.thread_id
		JOIN client_acks c ON c.message_id=m.id
		WHERE m.id=? AND r.owner_id=? AND c.client_id=?`, first, b.Owner.ID, b.Agent.ID).Scan(&marks); err != nil || marks != 1 {
		t.Fatal("lost read history")
	}
	for _, e := range []enrollment{a, b, other, next} {
		expectLinks(t, r, e)
		for scope, key := range e.credentials() {
			checkAccess(t, r, key, scope, e.Agent)
		}
		if inbox, err := r.ClientInbox(ctx, e.Keys.Read); err != nil || len(inbox) != 0 {
			t.Fatal("exposed backlog")
		}
	}
	for _, pair := range [][2]enrollment{{a, b}, {b, a}, {next, b}, {b, next}} {
		if link, err := r.ClientStart(ctx, pair[0].Keys.Send, pair[1].Agent.Address, "fresh", "new note"); err != ErrDenied || link != (ClientLink{}) {
			t.Fatal("paused project accepted a new request")
		}
	}
	if _, err := r.RequestPair(ctx, sam.Owner.Token, sam.Keys.Send, next.Agent.ID, "new", "note"); err != ErrDenied {
		t.Fatal("paused project allowed Muse")
	}
	var rejected int
	if err := r.db.QueryRow("SELECT count(*) FROM direct_messages WHERE request_key IN ('new','fresh')").Scan(&rejected); err != nil || rejected != 0 {
		t.Fatal("stored rejected note")
	}
	if err := r.SetProjectPaused(ctx, alex.Owner.Token, "household", false); err != nil {
		t.Fatal(err)
	}
	checkView(t, r, alex, sam, unrelated, "outgoing", firstNote, 0)
	for _, id := range []string{released, legacy} {
		if r.DecidePair(ctx, alex.Owner.Token, id, "accept") != ErrDenied {
			t.Fatal("restored released request")
		}
	}
	if _, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "first", firstNote); err != ErrDenied {
		t.Fatal("reused old key")
	}
	fresh := startLink(t, r, a, b, "fresh")
	if fresh == active || r.DecidePair(ctx, b.Owner.Token, fresh, "accept") != ErrDenied {
		t.Fatal("fresh request bypassed consent")
	}
	if r.DecidePair(ctx, a.Owner.Token, fresh, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, fresh, "accept") != nil {
		t.Fatal("could not grant fresh consent")
	}
	if _, err := r.ClientRead(ctx, a.Keys.Read, active, msg); err != ErrDenied {
		t.Fatal("recovered closed message")
	}
	if _, err := r.SendDirect(ctx, b.Keys.Send, active, "reply", "queued", ""); err != ErrDenied {
		t.Fatal("replayed prior send")
	}
	if inbox, err := r.ClientInbox(ctx, a.Keys.Read); err != nil || len(inbox) != 0 {
		t.Fatal("released backlog")
	}
	if inbox, err := r.ClientInbox(ctx, b.Keys.Read); err != nil || len(inbox) != 1 || inbox[0].ThreadID != fresh {
		t.Fatal("expected only the new first note")
	}
}

func TestProjectPauseIsolation(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	writer := projectClient(t, r, a.Owner, "kite", "kite")
	reviewer := projectClient(t, r, a.Owner, "reader", "kite")
	for _, token := range []string{"", writer.Keys.Send, b.Owner.Token} {
		if err := r.SetProjectPaused(ctx, token, "kite", true); err != ErrDenied {
			t.Fatal("unauthorized pause")
		}
	}
	collision := projectClient(t, r, b.Owner, "kite", "kite")
	peer := projectClient(t, r, b.Owner, "reader", "kite")
	link := startLink(t, r, collision, peer, "other")
	shared := startLink(t, r, a, b, "shared")
	own := startLink(t, r, writer, reviewer, "own")
	if r.DecidePair(ctx, a.Owner.Token, own, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, link, "allow") != nil {
		t.Fatal("consent")
	}
	before, err := r.Audit(ctx, b.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "kite", true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ClientStart(ctx, reviewer.Keys.Send, writer.Agent.Address, "another", firstNote); err != ErrDenied {
		t.Fatal("paused project accepted a start")
	}
	expectLinks(t, r, collision, ClientLink{link, peer.Agent.Address, "active"})
	expectLinks(t, r, a, ClientLink{shared, b.Agent.Address, "pending"})
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "kite", false); err != nil {
		t.Fatal(err)
	}
	if after, err := r.Audit(ctx, b.Owner.Token); err != nil || !slices.Equal(before, after) {
		t.Fatal("private pause changed other owner activity")
	}
	expectLinks(t, r, writer)
	expectLinks(t, r, reviewer)
	expectLinks(t, r, collision, ClientLink{link, peer.Agent.Address, "active"})
	expectLinks(t, r, a, ClientLink{shared, b.Agent.Address, "pending"})
}

func TestProjectPauseRollsBack(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	id := startLink(t, r, a, b, "first")
	before, err := r.Audit(ctx, a.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`CREATE TRIGGER fail_pause BEFORE INSERT ON audit_events
        WHEN NEW.kind='project_paused' BEGIN SELECT RAISE(ABORT,'failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := r.SetProjectPaused(ctx, b.Owner.Token, "household", true); err != errStore {
		t.Fatal("unaudited pause")
	}
	if after, err := r.Audit(ctx, a.Owner.Token); err != nil || !slices.Equal(before, after) {
		t.Fatal("closure escaped rolled back pause")
	}
	expectReview(t, r, a, b, id, "proposed")
	if err := r.DecidePair(ctx, a.Owner.Token, id, "allow"); err != nil {
		t.Fatal(err)
	}
}
