package identity

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-messenger/internal/clientid"
)

func clientKeys() Keys {
	return Keys{Read: newToken(), Send: newToken(), Listen: newToken()}
}

func digests(keys Keys) clientid.Digests {
	digest := func(k string) string { return base64.RawURLEncoding.EncodeToString(tokenDigest(k)) }
	return clientid.Digests{Read: digest(keys.Read), Send: digest(keys.Send), Listen: digest(keys.Listen)}
}

func TestClaimClient(t *testing.T) {
	r, a, b, path := muses(t)
	ctx := t.Context()
	keys := clientKeys()
	d := digests(keys)
	deny := func(inv, addr string, attempted clientid.Digests) {
		t.Helper()
		if got, err := r.ClaimClient(ctx, inv, addr, attempted); err != ErrDenied || got != (Agent{}) {
			t.Fatal("expected clean claim denial", err)
		}
	}
	const target = "@alex/nova"
	expired := mustInvite(t, r, a.Owner, "expired")
	deadline := r.now().Add(10 * time.Minute)
	r.now = func() time.Time { return deadline }
	deny(expired, "@alex/expired", d)
	old := mustInvite(t, r, a.Owner, "nova")
	inv := mustInvite(t, r, a.Owner, "nova")
	deny(old, target, d)
	for _, addr := range []string{"", "@sam/nova", "@alex/Nova", target + " ", "@alex/other"} {
		deny(inv, addr, d)
	}
	for _, value := range []string{"", d.Read + "=", d.Send, d.Listen} {
		invalid := d
		invalid.Read = value
		deny(inv, target, invalid)
	}
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	recovery := newToken()
	session := mustCommit(t, r, registration("alex", "first", recovery))
	for _, used := range []string{inv, a.Owner.Token, b.Keys.Listen, session.Token, recovery} {
		attempted := keys
		attempted.Send = used
		deny(inv, target, digests(attempted))
	}
	if _, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_claim BEFORE INSERT ON audit_events
            BEGIN SELECT RAISE(ABORT, 'private detail'); END`); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ClaimClient(ctx, inv, target, d); err != errStore || got != (Agent{}) {
		t.Fatal("failed audit leaked enrollment")
	}
	if _, err := r.db.ExecContext(ctx, "DROP TRIGGER fail_claim"); err != nil {
		t.Fatal(err)
	}
	client, err := r.ClaimClient(ctx, inv, target, d)
	id, _ := d.ID()
	if err != nil || client != (Agent{ID: id, OwnerID: a.Owner.ID, Address: target}) {
		t.Fatal("rollback lost invitation or changed identity", err)
	}
	deny(inv, target, digests(clientKeys()))
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil || len(events) == 0 || events[len(events)-1].Kind != "claimed" || events[len(events)-1].AgentID != id {
		t.Fatal("missing claim audit")
	}
	other := mustInvite(t, r, b.Owner, "nova")
	fresh := digests(clientKeys())
	mixed := fresh
	mixed.Listen = d.Read
	deny(other, "@sam/nova", mixed)
	if r.ApproveClient(ctx, b.Owner.Token, id, "kite") != ErrDenied || r.ApproveClient(ctx, keys.Send, id, "kite") != ErrDenied {
		t.Fatal("wrong approver")
	}
	for scope, key := range (enrollment{Keys: keys}).credentials() {
		checkAccess(t, r, key, scope, Agent{})
	}
	if got, err := r.ClientTarget(ctx, target); err != ErrDenied || got != (Agent{}) {
		t.Fatal("pending target exposed")
	}
	if _, err := r.ClientInbox(ctx, keys.Read); err != ErrDenied {
		t.Fatal("pending inbox exposed")
	}
	if r.Approve(ctx, a.Owner.Token, id) != ErrDenied {
		t.Fatal("approved terminal without a project")
	}
	for _, project := range []string{"", "1a", " kite", "Kite", "kite ", "kite/1", "abcdefghijklmnopqrstuvwxyz1234567"} {
		if r.ApproveClient(ctx, a.Owner.Token, id, project) != ErrDenied {
			t.Fatalf("accepted invalid project %q", project)
		}
	}
	if r.ApproveClient(ctx, a.Owner.Token, id, "kite") != nil {
		t.Fatal("approve")
	}
	if r.ApproveClient(ctx, a.Owner.Token, id, "household") != ErrDenied {
		t.Fatal("moved active client")
	}
	if got, err := r.ClientTarget(ctx, target); err != nil || got != client {
		t.Fatal("unresolvable client")
	}
	for _, addr := range []string{"@sam/nova", "@Alex/nova", target + " ", "@alex/nov", "@alex/muse"} {
		if got, err := r.ClientTarget(ctx, addr); err != ErrDenied || got != (Agent{}) {
			t.Fatal("wrong target resolved")
		}
	}
	for scope, key := range (enrollment{Keys: keys}).credentials() {
		checkAccess(t, r, key, scope, client)
		replacement, err := r.Rotate(ctx, a.Owner.Token, id, scope)
		if err != nil {
			t.Fatal(err)
		}
		checkAccess(t, r, replacement, scope, client)
	}
	deny(other, "@sam/nova", d)
	if _, err := r.ClaimClient(ctx, other, "@sam/nova", fresh); err != nil {
		t.Fatal("duplicate digest consumed invitation")
	}
	files, err := filepath.Glob(path + "*")
	if err != nil || len(files) == 0 {
		t.Fatal("missing store")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{inv, keys.Read, keys.Send, keys.Listen} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatal("raw client secret in registry")
			}
		}
	}
}

func approvedClient(t *testing.T, r *Registry, owner Owner, name string) enrollment {
	t.Helper()
	return projectClient(t, r, owner, name, "household")
}

func projectClient(t *testing.T, r *Registry, owner Owner, name, project string) enrollment {
	t.Helper()
	e := enrollment{Owner: owner, Keys: clientKeys(), Invitation: mustInvite(t, r, owner, name)}
	var err error
	e.Agent, err = r.ClaimClient(t.Context(), e.Invitation, address(owner.Handle, name), digests(e.Keys))
	if err != nil || r.ApproveClient(t.Context(), owner.Token, e.Agent.ID, project) != nil {
		t.Fatal("client setup failed", err)
	}
	return e
}

func TestClientConversations(t *testing.T) {
	r, a, b, _ := muses(t)
	ctx := t.Context()
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	nova := approvedClient(t, r, a.Owner, "nova")
	other := approvedClient(t, r, b.Owner, "nova")
	original := request(t, r, a, b, "original")
	if err := r.DecidePair(ctx, b.Owner.Token, original, "accept"); err != nil {
		t.Fatal(err)
	}
	first := request(t, r, b, nova, "one")
	second := request(t, r, a, other, "two")
	if r.DecidePair(ctx, b.Owner.Token, second, "accept") != nil {
		t.Fatal("accept")
	}
	if v, err := r.ClientConversations(ctx, nova.Keys.Read); err != ErrDenied || v != nil {
		t.Fatal("client read owner view")
	}
	for _, owner := range []Owner{a.Owner, b.Owner} {
		views, err := r.ClientConversations(ctx, owner.Token)
		if err != nil || len(views) != 2 {
			t.Fatal("expected two distinct client pairs", err)
		}
		want := map[string]struct{ local, peer, state string }{
			first:  {"@alex/nova", "@sam/muse", "incoming"},
			second: {"@alex/muse", "@sam/nova", "active"},
		}
		for _, v := range views {
			w := want[v.Thread.ID]
			if owner == b.Owner {
				w.local, w.peer = w.peer, w.local
				if w.state == "incoming" {
					w.state = "outgoing"
				}
			}
			if v.Local != w.local || v.Peer != w.peer || v.Thread.State != w.state {
				t.Fatal("wrong owner view")
			}
			if v.Thread.ID == first && (v.Thread.Note != firstNote || len(v.Thread.Messages) != 0) {
				t.Fatal("pending review lost note")
			}
			if v.Thread.ID == second && (v.Thread.Note != "" || len(v.Thread.Messages) != 1 || v.Thread.Messages[0].Body != firstNote) {
				t.Fatal("accepted view lost history")
			}
			delete(want, v.Thread.ID)
		}
	}
	if r.DecidePair(ctx, a.Owner.Token, first, "decline") != nil || r.Disable(ctx, b.Owner.Token, other.Agent.ID) != nil {
		t.Fatal("close")
	}
	if v, err := r.ClientConversations(ctx, a.Owner.Token); err != nil || v == nil || len(v) != 0 {
		t.Fatal("closed client pair listed")
	}
}

func TestClientInbox(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	nova := approvedClient(t, r, a.Owner, "nova")
	other := approvedClient(t, r, a.Owner, "other")
	id := request(t, r, b, nova, "one")
	unrelated := request(t, r, b, other, "two")
	seeded := request(t, r, b, a, "original")
	if err := r.DecidePair(ctx, a.Owner.Token, seeded, "accept"); err != nil {
		t.Fatal(err)
	}
	var first string
	if r.db.QueryRowContext(ctx, "SELECT id FROM direct_messages WHERE thread_id=?", id).Scan(&first) != nil {
		t.Fatal("held message missing")
	}
	denyRead := func(key, thread, message string) {
		t.Helper()
		if got, err := r.ClientRead(ctx, key, thread, message); err != ErrDenied || got != (ClientMessage{}) {
			t.Fatal("unauthorized body")
		}
	}
	denyInbox := func(key string) {
		t.Helper()
		if got, err := r.ClientInbox(ctx, key); err != ErrDenied || got != nil {
			t.Fatal("unauthorized inbox")
		}
		denyRead(key, id, first)
	}
	empty := func() {
		t.Helper()
		if got, err := r.ClientInbox(ctx, nova.Keys.Read); err != nil || got == nil || len(got) != 0 {
			t.Fatal("expected empty inbox", err)
		}
		denyRead(nova.Keys.Read, id, first)
	}
	empty()
	if r.DecidePair(ctx, nova.Keys.Read, id, "accept") != ErrDenied ||
		r.DecidePair(ctx, a.Owner.Token, id, "accept") != nil ||
		r.DecidePair(ctx, a.Owner.Token, unrelated, "accept") != nil {
		t.Fatal("consent")
	}
	for _, key := range []string{nova.Keys.Send, nova.Keys.Listen, b.Keys.Read, a.Owner.Token, nova.Agent.ID} {
		denyInbox(key)
	}
	foreign := checkView(t, r, b, other, unrelated, "active", "", 1).Messages[0].ID
	denyRead(nova.Keys.Read, seeded, checkView(t, r, b, a, seeded, "active", "", 1).Messages[0].ID)
	denyRead(nova.Keys.Read, id, "")
	denyRead(nova.Keys.Read, "", first)
	denyRead(nova.Keys.Read, unrelated, foreign)
	denyRead(nova.Keys.Read, unrelated, first)
	denyRead(nova.Keys.Read, id, foreign)
	denyRead(other.Keys.Read, id, first)
	if _, err := r.SendDirect(ctx, nova.Keys.Send, id, "cross", "reply", foreign); err != ErrDenied {
		t.Fatal("cross-thread reply reference")
	}
	for _, key := range []string{nova.Keys.Read, nova.Keys.Listen, other.Keys.Send} {
		if _, err := r.SendDirect(ctx, key, id, "reply", "reply", first); err != ErrDenied {
			t.Fatal("foreign or wrong-scope send")
		}
	}
	reply, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", first)
	if err != nil {
		t.Fatal(err)
	}
	denyRead(nova.Keys.Read, id, reply)
	next, err := r.SendDirect(ctx, b.Keys.Send, id, "next", "next", reply)
	if err != nil {
		t.Fatal(err)
	}
	when := r.now()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	owners, err := r.ResumeProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token := owners[0].Token
	if retried, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", first); err != nil || retried != reply {
		t.Fatal("retry after reopen")
	}
	for range 2 {
		got, err := r.ClientInbox(ctx, nova.Keys.Read)
		if err != nil || len(got) != 2 {
			t.Fatal("incorrect inbox after restart", err)
		}
		for i, want := range []ClientMessage{
			{ThreadID: id, ID: first, From: "@sam/muse", At: when},
			{ThreadID: id, ID: next, From: "@sam/muse", At: when, ReplyTo: reply},
		} {
			if got[i] != want {
				t.Fatal("metadata included content or wrong message")
			}
			want.Body = []string{firstNote, "next"}[i]
			if msg, err := r.ClientRead(ctx, nova.Keys.Read, id, want.ID); err != nil || msg != want {
				t.Fatal("incorrect message body", err)
			}
		}
	}
	if r.Revoke(ctx, token, nova.Agent.ID, "read") != nil {
		t.Fatal("revoke")
	}
	denyInbox(nova.Keys.Read)
	nova.Keys.Read, err = r.Rotate(ctx, token, nova.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	if msg, err := r.ClientRead(ctx, nova.Keys.Read, id, first); err != nil || msg.Body != firstNote {
		t.Fatal("replacement read failed")
	}
	if r.DecidePair(ctx, token, id, "disconnect") != nil {
		t.Fatal("disconnect")
	}
	empty()
	if _, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", first); err != ErrDenied {
		t.Fatal("obsolete retry")
	}
	if got, err := r.ClientInbox(ctx, other.Keys.Read); err != nil || len(got) != 1 || got[0].ID != foreign {
		t.Fatal("unrelated pair lost")
	}
	if r.Disable(ctx, token, other.Agent.ID) != nil {
		t.Fatal("disable")
	}
	denyInbox(other.Keys.Read)
	denyRead(other.Keys.Read, unrelated, foreign)
	if got, err := r.ClientTarget(ctx, other.Agent.Address); err != ErrDenied || got != (Agent{}) {
		t.Fatal("disabled target")
	}
}
