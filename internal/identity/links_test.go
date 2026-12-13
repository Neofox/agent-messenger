package identity

import (
	"slices"
	"strings"
	"testing"
)

func linkClients(t *testing.T, shared bool) (*Registry, enrollment, enrollment, string) {
	t.Helper()
	r, a, b, path := muses(t)
	if err := r.InitializeProfile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if shared {
		b = a
	}
	return r, approvedClient(t, r, a.Owner, "writer"), approvedClient(t, r, b.Owner, "reviewer"), path
}

func TestLegacyRequestCannotBypassClientApproval(t *testing.T) {
	r, a, b, _ := linkClients(t, false)
	if id, err := r.RequestPair(t.Context(), a.Owner.Token, a.Keys.Send, b.Agent.ID, "start", firstNote); err != ErrDenied || id != "" {
		t.Fatal("owner bypassed terminal proposal")
	}
}

func TestRequirePositiveConsent(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := linkClients(t, false)
	if _, err := r.db.Exec("INSERT INTO pairs VALUES ('forged',?,?,'active')", a.Agent.ID, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendDirect(ctx, b.Keys.Send, "forged", "send", firstNote, ""); err != ErrDenied {
		t.Error("sent without consent")
	}
	if _, err := r.Incoming(ctx, a.Keys.Read, "forged"); err != ErrDenied {
		t.Error("read without consent")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := OpenExisting(path); err == nil {
		got.Close()
		t.Fatal("reopened active terminal pair without consent")
	}
}

func startLink(t *testing.T, r *Registry, a, b enrollment, key string) string {
	t.Helper()
	link, err := r.ClientStart(t.Context(), a.Keys.Send, b.Agent.Address, key, firstNote)
	if err != nil || link.State != "pending" || link.Peer != b.Agent.Address || link.ThreadID == "" {
		t.Fatal("failed to propose pair", err)
	}
	return link.ThreadID
}

func expectLinks(t *testing.T, r *Registry, e enrollment, want ...ClientLink) {
	t.Helper()
	got, err := r.ClientThreads(t.Context(), e.Keys.Read)
	if err != nil || got == nil || !slices.Equal(got, want) {
		t.Fatal("incorrect visible agent links", err)
	}
}

func expectReview(t *testing.T, r *Registry, a, b enrollment, id, state string) Thread {
	t.Helper()
	views, err := r.ClientConversations(t.Context(), a.Owner.Token)
	if err != nil || len(views) != 1 {
		t.Fatal("missing or duplicate owner view", err)
	}
	v := views[0]
	if v.LocalID != a.Agent.ID || v.PeerID != b.Agent.ID || v.Local != a.Agent.Address || v.Peer != b.Agent.Address || v.Thread.ID != id || v.Thread.State != state {
		t.Fatal("incorrect orientation or review state")
	}
	if state != "active" && (v.Thread.Note != firstNote || len(v.Thread.Messages) > 0) {
		t.Fatal("incorrect held note")
	}
	return v.Thread
}

func TestClientProposalAndRelease(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := linkClients(t, false)
	other := approvedClient(t, r, b.Owner, "other")
	reopen := func() {
		t.Helper()
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		r = openTestRegistry(t, path)
	}
	before, err := r.Audit(ctx, b.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	id := startLink(t, r, a, b, "first")
	reopen()
	if startLink(t, r, a, b, "first") != id {
		t.Fatal("retry changed identity")
	}
	for _, attempt := range []struct {
		from, to  enrollment
		key, body string
	}{
		{a, b, "first", "changed"}, {a, other, "first", firstNote}, {a, b, "another", firstNote}, {b, a, "reverse", firstNote},
	} {
		if got, err := r.ClientStart(ctx, attempt.from.Keys.Send, attempt.to.Agent.Address, attempt.key, attempt.body); err != ErrDenied || got != (ClientLink{}) {
			t.Fatal("competing retry accepted")
		}
	}
	expectReview(t, r, a, b, id, "proposed")
	checkView(t, r, a, b, id, "proposed", firstNote, 0)
	checkView(t, r, b, a, "", "idle", "", 0)
	if views, err := r.ClientConversations(ctx, b.Owner.Token); err != nil || len(views) != 0 {
		t.Fatal("unreleased proposal leaked")
	}
	for _, action := range []string{"allow", "accept", "decline", "withdraw", "disconnect"} {
		if r.DecidePair(ctx, b.Owner.Token, id, action) != ErrDenied {
			t.Fatal("peer could act on private proposal")
		}
	}
	if after, err := r.Audit(ctx, b.Owner.Token); err != nil || !slices.Equal(before, after) {
		t.Fatal("private proposal changed peer audit")
	}
	held := func() {
		t.Helper()
		expectLinks(t, r, a, ClientLink{id, b.Agent.Address, "pending"})
		expectLinks(t, r, b)
		for _, e := range []enrollment{a, b} {
			if got, err := r.ClientInbox(ctx, e.Keys.Read); err != nil || len(got) != 0 {
				t.Fatal("released early")
			}
			if _, err := r.SendDirect(ctx, e.Keys.Send, id, "early", firstNote, ""); err != ErrDenied {
				t.Fatal("early send")
			}
		}
	}
	held()
	if r.DecidePair(ctx, a.Keys.Send, id, "allow") != ErrDenied || r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil {
		t.Fatal("sender review")
	}
	reopen()
	held()
	expectReview(t, r, a, b, id, "outgoing")
	expectReview(t, r, b, a, id, "incoming")
	if after, err := r.Audit(ctx, b.Owner.Token); err != nil || len(after) != len(before)+1 || after[len(before)].Kind != "pair_received" {
		t.Fatal("no shared request event")
	}
	if r.DecidePair(ctx, a.Owner.Token, id, "allow") != ErrDenied || r.DecidePair(ctx, a.Owner.Token, id, "accept") != ErrDenied || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("peer acceptance")
	}
	reopen()
	active := ClientLink{id, b.Agent.Address, "active"}
	if got, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "first", firstNote); err != nil || got != active {
		t.Fatal("active retry failed")
	}
	expectLinks(t, r, a, active)
	expectLinks(t, r, b, ClientLink{id, a.Agent.Address, "active"})
	checkUnread(t, expectReview(t, r, a, b, id, "active"), 0, 0)
	v := expectReview(t, r, b, a, id, "active")
	checkUnread(t, v, 1, 1)
	if len(v.Messages) != 1 || v.Messages[0].Body != firstNote {
		t.Fatal("lost or duplicated note")
	}
	first := v.Messages[0].ID
	if r.MarkOwnerRead(ctx, a.Owner.Token, id, first) != ErrDenied || r.ClientAck(ctx, a.Keys.Read, id, first) != ErrDenied {
		t.Fatal("wrong direction")
	}
	if r.ClientAck(ctx, b.Keys.Read, id, first) != nil || r.MarkOwnerRead(ctx, b.Owner.Token, id, first) != nil {
		t.Fatal("mark failed")
	}
	reopen()
	checkUnread(t, expectReview(t, r, b, a, id, "active"), 0, 0)
	if r.DecidePair(ctx, b.Owner.Token, id, "disconnect") != nil {
		t.Fatal("disconnect")
	}
	reopen()
	expectLinks(t, r, a)
	expectLinks(t, r, b)
	if _, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "first", firstNote); err != ErrDenied {
		t.Fatal("closed retry")
	}
	fresh := startLink(t, r, a, b, "fresh")
	if fresh == id || r.DecidePair(ctx, b.Owner.Token, id, "accept") != ErrDenied {
		t.Fatal("stale approval")
	}
}

func TestSharedOwnerTerminalTraffic(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := linkClients(t, true)
	third := approvedClient(t, r, a.Owner, "other")
	id := startLink(t, r, a, b, "first")
	expectReview(t, r, a, b, id, "proposed")
	expectLinks(t, r, b)
	if r.DecidePair(ctx, a.Owner.Token, id, "accept") != ErrDenied || r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil {
		t.Fatal("shared owner approval")
	}
	reopen := func() {
		t.Helper()
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		r = openTestRegistry(t, path)
	}
	reopen()
	expectLinks(t, r, b, ClientLink{id, a.Agent.Address, "active"})
	first, err := r.ClientInbox(ctx, b.Keys.Read)
	if err != nil || len(first) != 1 || first[0].From != a.Agent.Address || first[0].Body != "" {
		t.Fatal("incorrect inbox")
	}
	mid := first[0].ID
	reply, err := r.SendDirect(ctx, b.Keys.Send, id, "reply", "reply", mid)
	if err != nil {
		t.Fatal(err)
	}
	reopen()
	if msg, err := r.ClientRead(ctx, a.Keys.Read, id, reply); err != nil || msg.From != b.Agent.Address || msg.ReplyTo != mid || msg.Body != "reply" {
		t.Fatal("wrong reply")
	}
	checkUnread(t, expectReview(t, r, a, b, id, "active"), 2, 2)
	if r.MarkOwnerRead(ctx, a.Owner.Token, id, mid) != nil || r.ClientAck(ctx, a.Keys.Read, id, reply) != nil {
		t.Fatal("mark one direction")
	}
	reopen()
	checkUnread(t, expectReview(t, r, a, b, id, "active"), 1, 1)
	if got, err := r.ClientInbox(ctx, b.Keys.Read); err != nil || !slices.Equal(got, first) {
		t.Fatal("cleared unrelated queue")
	}
	if r.MarkOwnerRead(ctx, a.Owner.Token, id, reply) != nil || r.ClientAck(ctx, b.Keys.Read, id, mid) != nil {
		t.Fatal("mark other direction")
	}
	reopen()
	checkUnread(t, expectReview(t, r, a, b, id, "active"), 0, 0)
	if msg, err := r.ClientRead(ctx, b.Keys.Read, id, mid); err != nil || msg.Body != firstNote {
		t.Fatal("acknowledged message lost")
	}
	expectLinks(t, r, third)
	another := startLink(t, r, a, third, "another")
	if r.DecidePair(ctx, a.Owner.Token, another, "allow") != nil {
		t.Fatal("second link")
	}
	for _, thread := range []string{id, another} {
		if _, err := r.ClientRead(ctx, third.Keys.Read, thread, mid); err != ErrDenied || r.ClientAck(ctx, third.Keys.Read, thread, mid) != ErrDenied {
			t.Fatal("cross-link read or ack")
		}
		if _, err := r.SendDirect(ctx, third.Keys.Send, thread, "send", firstNote, mid); err != ErrDenied {
			t.Fatal("cross-link reply")
		}
	}
	if _, err := r.SendDirect(ctx, third.Keys.Send, id, "send", firstNote, ""); err != ErrDenied {
		t.Fatal("unrelated sender")
	}
	if r.Disable(ctx, a.Owner.Token, b.Agent.ID) != nil {
		t.Fatal("disable")
	}
	reopen()
	expectLinks(t, r, a, ClientLink{another, third.Agent.Address, "active"})
	if _, err := r.ClientRead(ctx, a.Keys.Read, id, reply); err != ErrDenied {
		t.Fatal("disabled link read")
	}
}

func TestClientStartScopeAndTarget(t *testing.T) {
	ctx := t.Context()
	r, m, n, _ := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := approvedClient(t, r, m.Owner, "writer"), approvedClient(t, r, n.Owner, "reviewer")
	pending := clientKeys()
	if _, err := r.ClaimClient(ctx, mustInvite(t, r, m.Owner, "pending"), "@alex/pending", digests(pending)); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{a.Keys.Send, m.Keys.Read, a.Owner.Token, a.Keys.Listen, pending.Read} {
		if got, err := r.ClientThreads(ctx, key); err != ErrDenied || got != nil {
			t.Fatal("wrong threads grant")
		}
	}
	deny := func(token, peer, key, body string) {
		t.Helper()
		if got, err := r.ClientStart(ctx, token, peer, key, body); err != ErrDenied || got != (ClientLink{}) {
			t.Fatal("start should be denied")
		}
	}
	for _, key := range []string{a.Keys.Read, m.Keys.Send, a.Owner.Token, a.Keys.Listen, pending.Send} {
		deny(key, b.Agent.Address, "id", firstNote)
	}
	for _, peer := range []string{a.Agent.Address, m.Agent.Address, n.Agent.Address, "@alex/pending", "@sam/Reviewer", b.Agent.Address + " ", b.Agent.ID} {
		deny(a.Keys.Send, peer, "id", firstNote)
	}
	deny(a.Keys.Send, b.Agent.Address, "!", firstNote)
	deny(a.Keys.Send, b.Agent.Address, "id", strings.Repeat("a", 513))
	id := request(t, r, m, b, "legacy")
	expectLinks(t, r, b)
	if err := r.DecidePair(ctx, b.Owner.Token, id, "accept"); err != nil {
		t.Fatal(err)
	}
	expectLinks(t, r, b, ClientLink{id, m.Agent.Address, "active"})
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	deny(a.Keys.Send, b.Agent.Address, "id", firstNote)
}

func TestClientThreadsHidesPendingLegacyStart(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	client := approvedClient(t, r, a.Owner, "writer")
	peer := approvedClient(t, r, a.Owner, "reviewer")
	pending := ClientLink{startLink(t, r, client, peer, "terminal"), peer.Agent.Address, "pending"}
	legacy := request(t, r, client, b, "legacy")
	expectLinks(t, r, client, pending)
	if err := r.DecidePair(ctx, b.Owner.Token, legacy, "accept"); err != nil {
		t.Fatal(err)
	}
	expectLinks(t, r, client, pending, ClientLink{legacy, b.Agent.Address, "active"})
}

func TestConcurrentClientStarts(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		ctx := t.Context()
		r, a, b, path := linkClients(t, false)
		start := make(chan struct{})
		type result struct {
			link ClientLink
			err  error
		}
		done := make(chan result, 2)
		for i, store := range []*Registry{r, openTestRegistry(t, path)} {
			from, to := a, b
			if i == 1 && reverse {
				from, to = to, from
			}
			go func() {
				<-start
				link, err := store.ClientStart(ctx, from.Keys.Send, to.Agent.Address, "id", firstNote)
				done <- result{link, err}
			}()
		}
		close(start)
		x, y := <-done, <-done
		if x.err != nil {
			x, y = y, x
		}
		if x.err != nil || x.link.ThreadID == "" || reverse && y.err != ErrDenied || !reverse && x != y {
			t.Fatal("concurrent start invariant failed")
		}
		var n int
		if err := r.db.QueryRow("SELECT count(*) FROM direct_messages").Scan(&n); err != nil || n != 1 {
			t.Fatal("duplicate first note")
		}
	}
}

func TestClientCancellation(t *testing.T) {
	for _, action := range []string{"withdraw", "revoke", "disable", "shared-withdraw", "decline", "shared-revoke"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, path := linkClients(t, false)
			before, err := r.Audit(ctx, b.Owner.Token)
			if err != nil {
				t.Fatal(err)
			}
			id := startLink(t, r, a, b, "first")
			shared := strings.HasPrefix(action, "shared-") || action == "decline"
			if shared && r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil {
				t.Fatal("release")
			}
			newSend, err := r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "first", firstNote); err != ErrDenied {
				t.Fatal("old key works")
			}
			a.Keys.Send = newSend
			if startLink(t, r, a, b, "first") != id {
				t.Fatal("retry after rotation")
			}
			switch action {
			case "withdraw", "shared-withdraw":
				err = r.DecidePair(ctx, a.Owner.Token, id, "withdraw")
			case "decline":
				err = r.DecidePair(ctx, b.Owner.Token, id, "decline")
			case "disable":
				err = r.Disable(ctx, b.Owner.Token, b.Agent.ID)
			default:
				err = r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send")
			}
			if err != nil || r.Close() != nil {
				t.Fatal("close", err)
			}
			r = openTestRegistry(t, path)
			if !shared {
				got, err := r.Audit(ctx, b.Owner.Token)
				if action == "disable" && len(got) > 0 && got[len(got)-1].Kind == "disabled" {
					got = got[:len(got)-1]
				}
				if err != nil || !slices.Equal(got, before) {
					t.Fatal("unreleased closure leaked")
				}
			}
			expectLinks(t, r, a)
			if r.DecidePair(ctx, b.Owner.Token, id, "accept") != ErrDenied || r.DecidePair(ctx, a.Owner.Token, id, "allow") != ErrDenied {
				t.Fatal("stale decision")
			}
		})
	}
}

func TestMuseIDWithClientPrefix(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := muses(t)
	const prefixID = "cli_abcdefghijklmnopqr"
	if _, err := r.db.Exec("BEGIN; PRAGMA defer_foreign_keys=ON; UPDATE credentials SET agent_id=?1 WHERE agent_id=?2; UPDATE agents SET id=?1 WHERE id=?2; COMMIT", prefixID, a.Agent.ID); err != nil {
		t.Fatal(err)
	}
	a.Agent.ID = prefixID
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	c := approvedClient(t, r, b.Owner, "client")
	id := request(t, r, a, c, "legacy")
	if err := r.DecidePair(ctx, c.Owner.Token, id, "accept"); err != nil {
		t.Fatal("misclassified Muse", err)
	}
	expectLinks(t, r, c, ClientLink{id, a.Agent.Address, "active"})
	v := expectReview(t, r, c, a, id, "active")
	if r.ClientAck(ctx, c.Keys.Read, id, v.Messages[0].ID) != nil || r.MarkOwnerRead(ctx, c.Owner.Token, id, v.Messages[0].ID) != nil {
		t.Fatal("legacy read failed")
	}
	marker, err := r.ProfileDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(versionTwo + "DROP VIEW verified_pairs; DROP VIEW IF EXISTS pair_endpoints; DROP TABLE client_links; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := OpenExisting(path); err == nil {
		got.Close()
		t.Fatal("upgraded without marker")
	}
	r, err = OpenProfile(path, marker)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	checkUnread(t, expectReview(t, r, c, a, id, "active"), 0, 0)
	if inbox, err := r.ClientInbox(ctx, c.Keys.Read); err != nil || len(inbox) != 0 {
		t.Fatal("legacy acknowledgement lost")
	}
	if msg, err := r.ClientRead(ctx, c.Keys.Read, id, v.Messages[0].ID); err != nil || msg.Body != firstNote || msg.From != a.Agent.Address {
		t.Fatal("legacy history lost")
	}
}

func TestRejectMismatchedLinkEvidence(t *testing.T) {
	for name, damage := range map[string]string{
		"missing":     "DELETE FROM client_links",
		"wrong agent": "UPDATE client_links SET recipient_id=(SELECT id FROM agents WHERE name='other')",
		"wrong owner": "UPDATE client_links SET sender_owner=receiver_owner",
		"wrong phase": "UPDATE client_links SET stage='released'",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, path := linkClients(t, false)
			approvedClient(t, r, b.Owner, "other")
			id := startLink(t, r, a, b, "first")
			if r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
				t.Fatal("approve")
			}
			first := expectReview(t, r, b, a, id, "active").Messages[0].ID
			if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			expectLinks(t, r, b)
			if msgs, err := r.ClientInbox(ctx, b.Keys.Read); err != nil || len(msgs) != 0 {
				t.Fatal("invalid grant released inbox")
			}
			if _, err := r.ClientRead(ctx, b.Keys.Read, id, first); err != ErrDenied || r.ClientAck(ctx, b.Keys.Read, id, first) != ErrDenied || r.MarkOwnerRead(ctx, b.Owner.Token, id, first) != ErrDenied {
				t.Fatal("invalid grant read")
			}
			if _, err := r.SendDirect(ctx, b.Keys.Send, id, "reply", firstNote, first); err != ErrDenied {
				t.Fatal("invalid grant send")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenExisting(path); err == nil {
				got.Close()
				t.Fatal("invalid grant survived restart")
			}
		})
	}
}

func TestLegacyRequestRequiresPinnedMuse(t *testing.T) {
	r, a, b, path := linkClients(t, false)
	ctx := t.Context()
	agent, keys, err := r.Claim(ctx, mustInvite(t, r, a.Owner, "unpinned"))
	if err != nil || r.Approve(ctx, a.Owner.Token, agent.ID) != nil {
		t.Fatal("legacy agent")
	}
	if _, err := r.RequestPair(ctx, a.Owner.Token, keys.Send, b.Agent.ID, "legacy", firstNote); err != ErrDenied {
		t.Fatal("unpinned contact accepted")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	openTestRegistry(t, path)
}

func TestClosedReplyRequiresApproval(t *testing.T) {
	for _, stage := range []string{"approved", "proposed", "released"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, path := linkClients(t, false)
			id := startLink(t, r, a, b, "first")
			if r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
				t.Fatal("approve")
			}
			first := expectReview(t, r, b, a, id, "active").Messages[0].ID
			if _, err := r.SendDirect(ctx, b.Keys.Send, id, "reply", firstNote, first); err != nil {
				t.Fatal(err)
			}
			// No owner read or client acknowledgement can expose the damage.
			if err := r.DecidePair(ctx, a.Owner.Token, id, "disconnect"); err != nil {
				t.Fatal(err)
			}
			if stage != "approved" {
				if _, err := r.db.Exec("UPDATE client_links SET stage=? WHERE thread_id=?", stage, id); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := OpenExisting(path)
			if got != nil {
				defer got.Close()
			}
			if stage == "approved" && err != nil {
				t.Fatal("rejected valid closed history", err)
			}
			if stage != "approved" && err != errStore {
				t.Fatal("reopened closed reply without approval")
			}
		})
	}
}
