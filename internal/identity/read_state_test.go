package identity

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryRefusesDamagedReadState(t *testing.T) {
	for _, damage := range []string{
		"PRAGMA user_version = 2",
		"DROP TABLE IF EXISTS client_acks",
		"DROP TABLE IF EXISTS owner_reads",
		"CREATE TRIGGER unexpected BEFORE UPDATE ON owners BEGIN SELECT 1; END",
	} {
		t.Run(damage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "registry.db")
			r := openTestRegistry(t, path)
			if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, open := range []func(string) (*Registry, error){Open, OpenExisting} {
				if got, err := open(path); err == nil || got != nil {
					if got != nil {
						got.Close()
					}
					t.Fatal("opened damaged registry")
				}
				if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
					t.Fatal("modified damaged registry")
				}
			}
		})
	}
}

func TestRegistryValidatesStoredReadTargets(t *testing.T) {
	for name, damage := range map[string]string{
		"other thread":     "UPDATE owner_reads SET through_sequence = (SELECT max(sequence) FROM direct_messages)",
		"outgoing mark":    "UPDATE owner_reads SET through_sequence = (SELECT sequence FROM direct_messages WHERE request_key = 'reply')",
		"wrong owner":      "UPDATE owner_reads SET owner_id = (SELECT id FROM owners WHERE id <> owner_reads.owner_id)",
		"unrelated sender": "UPDATE direct_messages SET sender_id = (SELECT id FROM agents WHERE name = 'other') WHERE request_key = 'start'",
		"wrong client":     "UPDATE client_acks SET client_id = (SELECT id FROM agents WHERE name = 'other')",
		"outgoing ack":     "UPDATE client_acks SET message_id = (SELECT id FROM direct_messages WHERE request_key = 'reply')",
		"non-terminal ack": `UPDATE pairs SET recipient_id = (SELECT muse_id FROM owner_accounts JOIN owner_reads USING(owner_id))
			WHERE id = (SELECT thread_id FROM owner_reads);
			UPDATE client_acks SET client_id = (SELECT muse_id FROM owner_accounts JOIN owner_reads USING(owner_id))`,
		"non-Muse sender": "DELETE FROM owner_accounts",
		"pending mark":    "DELETE FROM client_acks; UPDATE pairs SET state = 'pending'",
		"pending ack":     "DELETE FROM owner_reads; UPDATE pairs SET state = 'pending'",
		"closed":          "",
		"disabled":        "",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, path := muses(t)
			if err := r.InitializeProfile(ctx); err != nil {
				t.Fatal(err)
			}
			nova := approvedClient(t, r, a.Owner, "nova")
			other := approvedClient(t, r, a.Owner, "other")
			id := request(t, r, b, nova, "start")
			if err := r.DecidePair(ctx, a.Owner.Token, id, "accept"); err != nil {
				t.Fatal(err)
			}
			first := checkView(t, r, nova, b, id, "active", "", 1).Messages[0].ID
			if r.MarkOwnerRead(ctx, a.Owner.Token, id, first) != nil || r.ClientAck(ctx, nova.Keys.Read, id, first) != nil {
				t.Fatal("could not record reads")
			}
			if _, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", ""); err != nil {
				t.Fatal(err)
			}
			if err := r.DecidePair(ctx, a.Owner.Token, request(t, r, b, other, "another"), "accept"); err != nil {
				t.Fatal(err)
			}
			var err error
			switch name {
			case "closed":
				err = r.DecidePair(ctx, a.Owner.Token, id, "disconnect")
			case "disabled":
				err = r.Disable(ctx, a.Owner.Token, nova.Agent.ID)
			default:
				_, err = r.db.Exec(damage)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenExisting(path)
			if reopened != nil {
				defer reopened.Close()
			}
			if damage == "" && err != nil {
				t.Fatal("rejected legitimate read history", err)
			}
			if damage != "" && err != errStore {
				t.Fatal("accepted inconsistent read state", err)
			}
		})
	}
}

func checkUnread(t *testing.T, view Thread, owner, agent int) {
	t.Helper()
	if view.OwnerUnread != owner || view.AgentUnread != agent {
		t.Fatalf("unread owner/agent = %d/%d, want %d/%d", view.OwnerUnread, view.AgentUnread, owner, agent)
	}
}

func TestUnreadRequiresAcceptance(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	nova := approvedClient(t, r, a.Owner, "nova")
	id := request(t, r, b, nova, "start")
	checkUnread(t, checkView(t, r, nova, b, id, "incoming", firstNote, 0), 0, 0)
	checkUnread(t, checkView(t, r, b, nova, id, "outgoing", firstNote, 0), 0, 0)
	if err := r.DecidePair(ctx, a.Owner.Token, id, "accept"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", ""); err != nil {
		t.Fatal(err)
	}
	checkUnread(t, checkView(t, r, b, nova, id, "active", "", 2), 1, 0)
	checkUnread(t, checkView(t, r, nova, b, id, "active", "", 2), 1, 1)
	if err := r.Revoke(ctx, a.Owner.Token, nova.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	views, err := r.ClientConversations(ctx, a.Owner.Token)
	if err != nil || len(views) != 1 {
		t.Fatal("missing client view", err)
	}
	checkUnread(t, views[0].Thread, 1, 1)
	if err := r.Revoke(ctx, a.Owner.Token, nova.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkOwnerRead(ctx, a.Owner.Token, id, views[0].Thread.Messages[0].ID); err != nil {
		t.Fatal(err)
	}
	checkUnread(t, checkView(t, r, nova, b, id, "active", "", 2), 0, 1)
}

func TestReadStateIndependentAndDurable(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	nova := approvedClient(t, r, a.Owner, "nova")
	id := request(t, r, b, nova, "start")
	if err := r.DecidePair(ctx, a.Owner.Token, id, "accept"); err != nil {
		t.Fatal(err)
	}
	first := checkView(t, r, nova, b, id, "active", "", 1).Messages[0]
	last, err := r.SendDirect(ctx, b.Keys.Send, id, "next", "next", "")
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	local := func() Thread { return checkView(t, r, nova, b, id, "active", "", 3) }
	peer := func() Thread { return checkView(t, r, b, nova, id, "active", "", 3) }
	checkUnread(t, local(), 2, 2)
	checkUnread(t, peer(), 1, 0)
	audit := func(owner Owner) int {
		t.Helper()
		events, err := r.Audit(ctx, owner.Token)
		if err != nil {
			t.Fatal(err)
		}
		return len(events)
	}
	beforeA, beforeB := audit(a.Owner), audit(b.Owner)
	for range 2 {
		if err := r.ClientAck(ctx, nova.Keys.Read, id, last); err != nil {
			t.Fatal(err)
		}
		if got, err := r.ClientInbox(ctx, nova.Keys.Read); err != nil || len(got) != 1 || got[0].ID != first.ID || got[0].Body != "" {
			t.Fatal("ack skipped earlier message or exposed content")
		}
		if got, err := r.ClientRead(ctx, nova.Keys.Read, id, last); err != nil || got.Body != "next" {
			t.Fatal("ack prevented exact read")
		}
		checkUnread(t, local(), 2, 1)
		checkUnread(t, peer(), 1, 0)
	}
	if err := r.MarkOwnerRead(ctx, a.Owner.Token, id, first.ID); err != nil {
		t.Fatal(err)
	}
	checkUnread(t, local(), 1, 1)
	for _, target := range []string{last, first.ID, last} {
		if err := r.MarkOwnerRead(ctx, a.Owner.Token, id, target); err != nil {
			t.Fatal(err)
		}
		checkUnread(t, local(), 0, 1)
		checkUnread(t, peer(), 1, 0)
	}
	if err := r.MarkOwnerRead(ctx, b.Owner.Token, id, reply); err != nil {
		t.Fatal(err)
	}
	checkUnread(t, peer(), 0, 0)
	if audit(a.Owner) != beforeA || audit(b.Owner) != beforeB {
		t.Fatal("read activity exposed in audit")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	checkUnread(t, local(), 0, 1)
	checkUnread(t, peer(), 0, 0)
	if got, err := r.Incoming(ctx, nova.Keys.Read, id); err != nil || len(got) != 2 || got[1].ID != last {
		t.Fatal("ack removed message history")
	}
	if err := r.ClientAck(ctx, nova.Keys.Read, id, first.ID); err != nil {
		t.Fatal(err)
	}
	checkUnread(t, local(), 0, 0)
	if got, err := r.ClientInbox(ctx, nova.Keys.Read); err != nil || got == nil || len(got) != 0 {
		t.Fatal("expected empty queue after restart and final ack")
	}
}

func TestReadStateAuthorization(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	nova := approvedClient(t, r, a.Owner, "nova")
	other := approvedClient(t, r, a.Owner, "other")
	id := request(t, r, b, nova, "start")
	var first string
	if err := r.db.QueryRow("SELECT id FROM direct_messages WHERE thread_id=?", id).Scan(&first); err != nil {
		t.Fatal(err)
	}
	denyBoth := func(thread, message string) {
		t.Helper()
		if r.MarkOwnerRead(ctx, a.Owner.Token, thread, message) != ErrDenied ||
			r.ClientAck(ctx, nova.Keys.Read, thread, message) != ErrDenied {
			t.Fatal("unauthorized mark or ack")
		}
	}
	denyBoth(id, first)
	unrelated := request(t, r, b, other, "other")
	for _, thread := range []string{id, unrelated} {
		if err := r.DecidePair(ctx, a.Owner.Token, thread, "accept"); err != nil {
			t.Fatal(err)
		}
	}
	foreign := checkView(t, r, other, b, unrelated, "active", "", 1).Messages[0].ID
	reply, err := r.SendDirect(ctx, nova.Keys.Send, id, "reply", "reply", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "?", first + "\x00", newID(), foreign, reply} {
		denyBoth(id, bad)
	}
	for _, bad := range []string{"", "?", id + "\x00", newID(), unrelated} {
		denyBoth(bad, first)
	}
	unrelatedToken := newToken()
	if _, err := r.db.Exec("INSERT INTO owners VALUES ('extra', 'extra', ?)", tokenDigest(unrelatedToken)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{b.Owner.Token, nova.Keys.Read, unrelatedToken, newToken()} {
		if r.MarkOwnerRead(ctx, bad, id, first) != ErrDenied {
			t.Fatal("unauthorized owner mark")
		}
	}
	for _, bad := range []string{other.Keys.Read, nova.Keys.Send, nova.Keys.Listen, b.Keys.Read, a.Owner.Token} {
		if r.ClientAck(ctx, bad, id, first) != ErrDenied {
			t.Fatal("unauthorized client ack")
		}
	}
	checkUnread(t, checkView(t, r, nova, b, id, "active", "", 2), 1, 1)
	if r.ClientAck(ctx, nova.Keys.Read, id, first) != nil || r.MarkOwnerRead(ctx, a.Owner.Token, id, first) != nil {
		t.Fatal("authorized operations refused")
	}
	rotated, err := r.Rotate(ctx, a.Owner.Token, nova.Agent.ID, "read")
	if err != nil || r.ClientAck(ctx, nova.Keys.Read, id, first) != ErrDenied || r.ClientAck(ctx, rotated, id, first) != nil {
		t.Fatal("rotation did not reauthorize retry")
	}
	if r.Revoke(ctx, a.Owner.Token, nova.Agent.ID, "read") != nil || r.ClientAck(ctx, rotated, id, first) != ErrDenied {
		t.Fatal("revoked retry accepted")
	}
	nova.Keys.Read, err = r.Rotate(ctx, a.Owner.Token, nova.Agent.ID, "read")
	if err != nil || r.DecidePair(ctx, b.Owner.Token, id, "disconnect") != nil {
		t.Fatal("disconnect setup failed")
	}
	denyBoth(id, first)
	fresh := request(t, r, b, nova, "fresh")
	if err := r.DecidePair(ctx, a.Owner.Token, fresh, "accept"); err != nil {
		t.Fatal(err)
	}
	denyBoth(id, first)
	denyBoth(fresh, first)
	view := checkView(t, r, nova, b, fresh, "active", "", 1)
	checkUnread(t, view, 1, 1)
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	denyBoth(fresh, view.Messages[0].ID)
}

func TestOwnerReadRacesArrival(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := muses(t)
	id := request(t, r, a, b, "start")
	if err := r.DecidePair(ctx, b.Owner.Token, id, "accept"); err != nil {
		t.Fatal(err)
	}
	first := checkView(t, r, b, a, id, "active", "", 1).Messages[0]
	second, err := r.SendDirect(ctx, a.Keys.Send, id, "next", "next", "")
	if err != nil {
		t.Fatal(err)
	}
	other := openTestRegistry(t, path)
	other.now = r.now
	start := make(chan struct{})
	done := make(chan error, 3)
	for store, target := range map[*Registry]string{r: first.ID, other: second} {
		go func() {
			<-start
			done <- store.MarkOwnerRead(ctx, b.Owner.Token, id, target)
		}()
	}
	go func() {
		<-start
		_, err := r.SendDirect(ctx, a.Keys.Send, id, "later", "later", "")
		done <- err
	}()
	close(start)
	for range 3 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	view := checkView(t, r, b, a, id, "active", "", 3)
	if view.Messages[2].At != first.At {
		t.Fatal("expected tied timestamps")
	}
	checkUnread(t, view, 1, 0)
}
