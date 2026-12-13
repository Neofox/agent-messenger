package identity

import (
	"slices"
	"testing"
)

// Remove only additions from v3. Old approval events had no scope.
const versionTwo = `
DROP VIEW live_pairs;
DROP VIEW live_routes;
DROP VIEW approved_terminals;
DROP TABLE terminal_projects;
DROP TABLE projects;
DROP INDEX agent_owner;
UPDATE audit_events SET scope='' WHERE kind='approved';
PRAGMA user_version=2;`

func TestProjectUpgrade(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := linkClients(t, false)
	pending, err := r.ClaimClient(ctx, mustInvite(t, r, a.Owner, "pending"), "@alex/pending", digests(clientKeys()))
	if err != nil {
		t.Fatal(err)
	}
	id := startLink(t, r, a, b, "first")
	if r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("consent")
	}
	msg := expectReview(t, r, b, a, id, "active").Messages[0].ID
	if r.ClientAck(ctx, b.Keys.Read, id, msg) != nil || r.MarkOwnerRead(ctx, b.Owner.Token, id, msg) != nil {
		t.Fatal("read history")
	}
	marker, err := r.ProfileDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(versionTwo); err != nil {
		t.Fatal(err)
	}
	before, err := r.Audit(ctx, a.Owner.Token)
	if err != nil || r.Close() != nil {
		t.Fatal("close")
	}
	if got, err := OpenExisting(path); err == nil {
		got.Close()
		t.Fatal("unverified upgrade")
	}
	wrong := marker
	wrong[0] ^= 1
	if got, err := OpenProfile(path, wrong); err == nil {
		got.Close()
		t.Fatal("wrong marker")
	}
	for range 2 {
		r, err = OpenProfile(path, marker)
		if err != nil {
			t.Fatal(err)
		}
		after, err := r.Audit(ctx, a.Owner.Token)
		if err != nil || !slices.Equal(before, after) {
			t.Fatal("changed audit")
		}
		for _, client := range []enrollment{a, b} {
			agents, err := r.Agents(ctx, client.Owner.Token)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(agents, func(s AgentState) bool {
				return s.ID == client.Agent.ID && s.Project == "household" && !s.ProjectPaused
			}) {
				t.Fatal("existing client not assigned to Household")
			}
			for _, s := range agents {
				if s.ID != client.Agent.ID && (s.Project != "" || s.ProjectPaused) {
					t.Fatal("assigned pending or nonterminal")
				}
			}
		}
		checkUnread(t, expectReview(t, r, b, a, id, "active"), 0, 0)
		if m, err := r.ClientRead(ctx, b.Keys.Read, id, msg); err != nil || m.Body != firstNote {
			t.Fatal("lost consent or history")
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
	r = openTestRegistry(t, path)
	if err := r.ApproveClient(ctx, a.Owner.Token, pending.ID, "kite"); err != nil {
		t.Fatal(err)
	}
}

func TestProjectApprovalRollback(t *testing.T) {
	ctx := t.Context()
	r, a, _, _ := muses(t)
	keys := clientKeys()
	pending, err := r.ClaimClient(ctx, mustInvite(t, r, a.Owner, "writer"), "@alex/writer", digests(keys))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec("CREATE TRIGGER fail_approval BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'error'); END"); err != nil {
		t.Fatal(err)
	}
	if err := r.ApproveClient(ctx, a.Owner.Token, pending.ID, "kite"); err != errStore {
		t.Fatal("approval succeeded without audit")
	}
	checkAccess(t, r, keys.Read, "read", Agent{})
	var n int
	if err := r.db.QueryRow("SELECT count(*) FROM projects").Scan(&n); err != nil || n != 0 {
		t.Fatal("project creation did not roll back")
	}
	if _, err := r.db.Exec("DROP TRIGGER fail_approval"); err != nil {
		t.Fatal(err)
	}
	if err := r.ApproveClient(ctx, a.Owner.Token, pending.ID, "kite"); err != nil {
		t.Fatal(err)
	}
	checkAccess(t, r, keys.Read, "read", pending)
}

func TestPrivateProjectConsent(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	writer := projectClient(t, r, a.Owner, "writer", "kite")
	reviewer := projectClient(t, r, a.Owner, "reviewer", "kite")
	other := projectClient(t, r, a.Owner, "other", "kite")
	different := projectClient(t, r, a.Owner, "different", "saturn")
	collision := projectClient(t, r, b.Owner, "collision", "kite")
	household := approvedClient(t, r, a.Owner, "shared")
	var before, after int
	if err := r.db.QueryRow("SELECT count(*) FROM audit_events").Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, peer := range []enrollment{different, collision, household} {
		for range 2 {
			if link, err := r.ClientStart(ctx, writer.Keys.Send, peer.Agent.Address, "first", firstNote); err != ErrDenied || link != (ClientLink{}) {
				t.Errorf("cross-project start to %s", peer.Agent.Address)
			}
		}
	}
	for _, pair := range [][2]enrollment{{writer, b}, {b, writer}} {
		if id, err := r.RequestPair(ctx, pair[0].Owner.Token, pair[0].Keys.Send, pair[1].Agent.ID, "muse", firstNote); err != ErrDenied || id != "" {
			t.Error("Muse bypassed private project")
		}
	}
	if err := r.db.QueryRow("SELECT (SELECT count(*) FROM audit_events)+(SELECT count(*) FROM pairs)+(SELECT count(*) FROM direct_messages)").Scan(&after); err != nil || after != before {
		t.Fatal("denied starts left residue")
	}
	id := startLink(t, r, writer, reviewer, "first")
	if inbox, err := r.ClientInbox(ctx, reviewer.Keys.Read); err != nil || len(inbox) != 0 {
		t.Fatal("project implied consent")
	}
	if r.DecidePair(ctx, b.Owner.Token, id, "allow") != ErrDenied || r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil {
		t.Fatal("wrong approving owner")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	inbox, err := r.ClientInbox(ctx, reviewer.Keys.Read)
	if err != nil || len(inbox) != 1 {
		t.Fatal("private pair did not survive restart")
	}
	msg := inbox[0].ID
	if m, err := r.ClientRead(ctx, reviewer.Keys.Read, id, msg); err != nil || m.Body != firstNote {
		t.Fatal("lost private pair message")
	}
	expectLinks(t, r, other)
	if _, err := r.ClientRead(ctx, other.Keys.Read, id, msg); err != ErrDenied {
		t.Fatal("third client read a private pair")
	}
}

func TestLiveProjectEligibility(t *testing.T) {
	for name, damage := range map[string]string{
		"missing sender":    "DELETE FROM terminal_projects WHERE agent_id=?",
		"missing recipient": "DELETE FROM terminal_projects WHERE agent_id<>?",
		"paused recipient":  "UPDATE projects SET paused=1 WHERE owner_id<>(SELECT owner_id FROM agents WHERE id=?)",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, path := linkClients(t, false)
			id := startLink(t, r, a, b, "first")
			if r.DecidePair(ctx, a.Owner.Token, id, "allow") != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
				t.Fatal("consent")
			}
			msg, err := r.SendDirect(ctx, a.Keys.Send, id, "second", "note", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.db.Exec(damage, a.Agent.ID); err != nil {
				t.Fatal(err)
			}
			if link, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "first", firstNote); err != ErrDenied || link != (ClientLink{}) {
				t.Error("start retry disclosed thread")
			}
			for _, key := range []string{"second", "third"} {
				if sent, err := r.SendDirect(ctx, a.Keys.Send, id, key, "note", ""); err != ErrDenied || sent != "" {
					t.Error("sent or retried")
				}
			}
			if inbox, err := r.ClientInbox(ctx, b.Keys.Read); err != nil || len(inbox) != 0 {
				t.Error("disclosed queue")
			}
			if m, err := r.ClientRead(ctx, b.Keys.Read, id, msg); err != ErrDenied || m != (ClientMessage{}) {
				t.Error("read body")
			}
			if _, err := r.Incoming(ctx, b.Keys.Read, id); err != ErrDenied {
				t.Error("read history")
			}
			if r.ClientAck(ctx, b.Keys.Read, id, msg) != ErrDenied || r.MarkOwnerRead(ctx, b.Owner.Token, id, msg) != ErrDenied {
				t.Error("advanced read state")
			}
			for _, e := range []enrollment{a, b} {
				if v, err := r.ClientConversations(ctx, e.Owner.Token); err != nil || len(v) != 0 {
					t.Error("disclosed owner conversation")
				}
				expectLinks(t, r, e)
			}
			checkView(t, r, a, b, "", "idle", "", 0)
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenExisting(path); err == nil {
				got.Close()
				t.Fatal("reopened inconsistent live contact")
			}
		})
	}
}

func TestApprovalKeepsProjectPaused(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	c := approvedClient(t, r, a.Owner, "writer")
	id := request(t, r, b, c, "muse")
	if _, err := r.db.Exec("UPDATE projects SET paused=1"); err != nil {
		t.Fatal(err)
	}
	next := approvedClient(t, r, a.Owner, "next")
	agents, err := r.Agents(ctx, a.Owner.Token)
	if err != nil || !slices.ContainsFunc(agents, func(s AgentState) bool { return s.ID == next.Agent.ID && s.Project == "household" && s.ProjectPaused }) {
		t.Fatal("approval reset paused project")
	}
	if r.DecidePair(ctx, a.Owner.Token, id, "accept") != ErrDenied {
		t.Error("accepted paused Muse link")
	}
	if got, err := r.RequestPair(ctx, b.Owner.Token, b.Keys.Send, c.Agent.ID, "muse", firstNote); err != ErrDenied || got != "" {
		t.Error("retried paused Muse link")
	}
	if _, err := r.ClientStart(ctx, c.Keys.Send, next.Agent.Address, "first", firstNote); err != ErrDenied {
		t.Fatal("started paused link")
	}
}

func TestPinnedTerminalStillRequiresProject(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := enrollmentRegistry(t)
	a := projectClient(t, r, owners[0], "muse", "kite")
	b := approvedClient(t, r, owners[1], "muse")
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ClientStart(ctx, b.Keys.Send, a.Agent.Address, "first", firstNote); err != ErrDenied {
		t.Fatal("pin bypassed terminal project")
	}
}

func TestProjectIntegrityWithoutOpenContacts(t *testing.T) {
	for name, damage := range map[string]string{
		"missing":     "DELETE FROM terminal_projects WHERE agent_id=?",
		"changed":     "UPDATE terminal_projects SET project='kite' WHERE agent_id=?",
		"nonterminal": "INSERT INTO terminal_projects SELECT id,owner_id,'kite' FROM agents WHERE name='muse' AND owner_id=(SELECT owner_id FROM agents WHERE id=?)",
	} {
		t.Run(name, func(t *testing.T) {
			r, a, _, path := muses(t)
			client := approvedClient(t, r, a.Owner, "writer")
			projectClient(t, r, a.Owner, "other", "kite")
			if _, err := r.db.Exec(damage, client.Agent.ID); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenExisting(path); err == nil {
				got.Close()
				t.Fatal("reopened inconsistent membership")
			}
		})
	}
}
