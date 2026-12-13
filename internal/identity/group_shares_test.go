package identity

import (
	"fmt"
	"reflect"
	"testing"

	"agent-messenger/internal/sharing"
)

func activeGroup(t *testing.T, r *Registry, a enrollment, peers ...enrollment) ClientGroup {
	t.Helper()
	group := proposeGroup(t, r, a, "team", "start", peers...)
	manageGroup(t, r, a, "approveGroup", group, "")
	return oneGroup(t, r, a)
}

func groupFile(g ClientGroup, key string, data []byte) sharing.GroupUpload {
	return sharing.GroupUpload{GroupID: g.GroupID, Audience: g.Audience, Key: key, Kind: "file", Name: "private", Files: []sharing.File{{Path: "private", Data: data}}}
}

func mustGroupShare(t *testing.T, r *Registry, a enrollment, u sharing.GroupUpload) string {
	t.Helper()
	id, err := r.GroupShare(t.Context(), a.Keys.Send, u)
	if err != nil || id == "" {
		t.Fatalf("group share %s: %v", u.Key, err)
	}
	return id
}

func denyGroupShare(t *testing.T, r *Registry, token string, u sharing.GroupUpload) {
	t.Helper()
	if id, err := r.GroupShare(t.Context(), token, u); err != ErrDenied || id != "" {
		t.Fatalf("wanted share denial for %s: %v", u.Key, err)
	}
}

func denyGroupFetch(t *testing.T, r *Registry, token, group, id, path string) {
	t.Helper()
	if got, err := r.GroupFetch(t.Context(), token, group, id, path); err != ErrDenied || !reflect.DeepEqual(got, sharing.GroupContent{}) {
		t.Fatal("expected exact fetch denial", err)
	}
}

func TestGroupShareDelivery(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	g := activeGroup(t, r, a, b, c)
	u := sharing.GroupUpload{GroupID: g.GroupID, Audience: g.Audience, Key: "folder", Kind: "folder", Name: "private", Files: []sharing.File{
		{Path: "empty", Data: []byte{}}, {Path: "test/a.bin", Data: []byte{0, 255}},
	}}
	id := mustGroupShare(t, r, a, u)
	u.Files[1].Data[1] = 1
	if err := r.GroupAck(ctx, b.Keys.Read, g.GroupID, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	owner := ownerGroupCounts(t, r, a, 1, 1)
	if len(owner.Messages) != 1 || owner.Messages[0].Attachment != "folder" || owner.Messages[0].Body != "Shared a folder." || owner.Messages[0].ReplyTo != "" {
		t.Fatal("unexpected owner note", owner.Messages)
	}
	if inbox, err := r.GroupInbox(ctx, c.Keys.Read, g.GroupID, ""); err != nil || len(inbox.Items) != 1 || inbox.Items[0] != owner.Messages[0].GroupItem {
		t.Fatal("other delivery changed", inbox, err)
	}
	if inbox, err := r.GroupInbox(ctx, b.Keys.Read, g.GroupID, ""); err != nil || len(inbox.Items) != 0 {
		t.Fatal("acknowledgement lost", err)
	}
	files := []sharing.FileInfo{
		{Path: "empty", SHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{Path: "test/a.bin", Size: 2, SHA256: "06eb7d6a69ee19e5fbdf749018d3d2abfa04bcbd1365db312eb86dc7169389b8"},
	}
	want := []sharing.GroupManifest{{GroupID: g.GroupID, ID: id, From: a.Agent.Address, Kind: "folder", Name: "private", Files: files}}
	for _, viewer := range []enrollment{a, b, c} {
		if got, err := r.GroupShares(ctx, viewer.Keys.Read, g.GroupID); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("manifest", got, err)
		}
		for i, f := range files {
			got, err := r.GroupFetch(ctx, viewer.Keys.Read, g.GroupID, id, f.Path)
			content := sharing.GroupContent{GroupID: g.GroupID, ID: id, Path: f.Path, Data: [][]byte{{}, {0, 255}}[i], SHA256: f.SHA256}
			if err != nil || !reflect.DeepEqual(got, content) {
				t.Fatal("exact file", got, err)
			}
		}
		if got, err := r.GroupRead(ctx, viewer.Keys.Read, g.GroupID, id); err != nil || got != owner.Messages[0] {
			t.Fatal("wrong read", got, err)
		}
		expectLinks(t, r, viewer)
	}
	for range 2 {
		if err := r.GroupUnshare(ctx, a.Keys.Send, g.GroupID, id); err != nil {
			t.Fatal("sender withdrawal", err)
		}
	}
	checkNoShares(t, r)
	denyGroupFetch(t, r, b.Keys.Read, g.GroupID, id, "empty")
	if page, err := r.GroupHistory(ctx, c.Keys.Read, g.GroupID, ""); err != nil || len(page.Items) != 1 || page.Items[0].Attachment != "removed" {
		t.Fatal("missing removed marker", page, err)
	}
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"group_approved", "group_share_sent", "group_share_removed"} {
		e := events[len(events)-3+i]
		if e.Kind != kind || e.Scope != "team" || e.AgentID != a.Agent.ID || e.Name != "writer" {
			t.Fatal("audit", e)
		}
	}
	postGroup(t, r, b, g, "reply", "Thanks", id)
}

func TestGroupSharePostQuota(t *testing.T) {
	r, a, b, _, _ := groupClients(t)
	g := activeGroup(t, r, a, b)
	u := groupFile(g, "first", []byte("private"))
	id := mustGroupShare(t, r, a, u)
	for i := range 49 {
		postGroup(t, r, b, g, fmt.Sprint(i), "body", "")
	}
	denyGroupShare(t, r, a.Keys.Send, groupFile(g, "extra", []byte{}))
	if mustGroupShare(t, r, a, u) != id {
		t.Fatal("retry at post cap")
	}
}

func TestGroupShareRetryKeysAndScopes(t *testing.T) {
	ctx := t.Context()
	r, owners, profile := profileRegistry(t)
	a := projectClient(t, r, owners[0], "writer", "kite")
	b := projectClient(t, r, owners[0], "reader", "kite")
	c := projectClient(t, r, owners[0], "other", "kite")
	foreign := projectClient(t, r, owners[1], "foreign", "kite")
	g := activeGroup(t, r, a, b)
	other := proposeGroup(t, r, a, "side", "side", c)
	manageGroup(t, r, a, "approveGroup", other, "")
	u := groupFile(g, "post", []byte("A"))
	for _, token := range []string{a.Owner.Token, a.Keys.Read, a.Keys.Listen, c.Keys.Send, foreign.Keys.Send} {
		denyGroupShare(t, r, token, u)
	}
	denyGroupShare(t, r, a.Keys.Send, groupFile(g, "bad", nil))
	plain := postGroup(t, r, a, g, "plain", "Shared a file.", "")
	if err := r.GroupUnshare(ctx, a.Keys.Send, g.GroupID, plain); err != ErrDenied {
		t.Fatal("unshared text")
	}
	if err := r.ManageGroup(ctx, a.Owner.Token, "unshareGroup", g.GroupID, plain); err != ErrDenied {
		t.Fatal("owner unshared text")
	}
	thread := shareThread(t, r, a, b, "direct")
	directID := mustShare(t, r, a, fileUpload(thread, "direct-file", []byte("A")))
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "direct-text", "Shared a file.", ""); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"plain", "start", "direct", "direct-file", "direct-text"} {
		denyGroupShare(t, r, a.Keys.Send, groupFile(g, key, []byte("A")))
	}
	id := mustGroupShare(t, r, a, u)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if mustGroupShare(t, r, a, u) != id {
		t.Fatal("duplicated retry")
	}
	denyPost(t, r, a.Keys.Send, g, u.Key, "Shared a file.", "")
	denyStart(t, r, a.Keys.Send, "another", u.Key, b.Agent.Address)
	denyShare(t, r, a.Keys.Send, fileUpload(thread, u.Key, []byte("A")))
	denyGroupShare(t, r, a.Keys.Send, groupFile(g, u.Key, []byte("B")))
	changed := u
	changed.Kind = "folder"
	denyGroupShare(t, r, a.Keys.Send, changed)
	changed = groupFile(oneGroup(t, r, c), u.Key, []byte("A"))
	denyGroupShare(t, r, a.Keys.Send, changed)
	denyGroupFetch(t, r, a.Keys.Read, other, id, u.Name)
	denyGroupFetch(t, r, a.Keys.Read, g.GroupID, id, "missing")
	denyFetch(t, r, a.Keys.Read, thread, id, u.Name)
	for _, token := range []string{a.Owner.Token, a.Keys.Send, a.Keys.Listen, c.Keys.Read, foreign.Keys.Read} {
		if got, err := r.GroupShares(ctx, token, g.GroupID); err != ErrDenied || got != nil {
			t.Fatal("unauthorized list", err)
		}
		denyGroupFetch(t, r, token, g.GroupID, id, u.Name)
	}
	for _, token := range []string{a.Owner.Token, a.Keys.Read, b.Keys.Send, c.Keys.Send, foreign.Keys.Send} {
		if err := r.GroupUnshare(ctx, token, g.GroupID, id); err != ErrDenied {
			t.Fatal("unauthorized withdrawal", err)
		}
	}
	if r.GroupUnshare(ctx, a.Keys.Send, other, id) != ErrDenied || r.ManageGroup(ctx, a.Owner.Token, "unshareGroup", other, id) != ErrDenied ||
		r.ManageGroup(ctx, foreign.Owner.Token, "unshareGroup", g.GroupID, id) != ErrDenied {
		t.Fatal("foreign withdrawal")
	}
	manageGroup(t, r, a, "unshareGroup", g.GroupID, id)
	manageGroup(t, r, a, "unshareGroup", g.GroupID, id)
	denyGroupShare(t, r, a.Keys.Send, u)
	denyPost(t, r, a.Keys.Send, g, u.Key, "Shared a file.", "")
	denyGroupFetch(t, r, b.Keys.Read, g.GroupID, id, u.Name)
	if got, err := r.Fetch(ctx, a.Keys.Read, thread, directID, "plan.txt"); err != nil || string(got.Data) != "A" {
		t.Fatal("direct share changed", err)
	}
}

func TestGroupShareMembershipBoundaries(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	g := activeGroup(t, r, a, b)
	u := groupFile(g, "a", []byte("A"))
	first := mustGroupShare(t, r, a, u)
	manageGroup(t, r, a, "addMember", g.GroupID, c.Agent.Address)
	next := oneGroup(t, r, c)
	denyGroupShare(t, r, a.Keys.Send, u)
	denyGroupShare(t, r, a.Keys.Send, groupFile(g, "new", []byte{}))
	denyGroupShare(t, r, a.Keys.Send, groupFile(next, u.Key, []byte("A")))
	denyPost(t, r, a.Keys.Send, next, "reply", "note", first)
	denyGroupFetch(t, r, c.Keys.Read, g.GroupID, first, u.Name)
	byB := mustGroupShare(t, r, b, groupFile(next, "b", []byte("B")))
	byA := mustGroupShare(t, r, a, groupFile(next, "another", []byte("A")))
	if got, err := r.GroupShares(ctx, b.Keys.Read, g.GroupID); err != nil || len(got) != 3 || got[0].ID != first || got[1].ID != byB || got[2].ID != byA {
		t.Fatal("existing reader", got, err)
	}
	if got, err := r.GroupShares(ctx, c.Keys.Read, g.GroupID); err != nil || len(got) != 2 || got[0].ID != byB || got[1].ID != byA {
		t.Fatal("new reader", got, err)
	}
	manageGroup(t, r, a, "removeMember", g.GroupID, b.Agent.Address)
	denyGroupFetch(t, r, b.Keys.Read, g.GroupID, first, u.Name)
	if _, err := r.GroupShares(ctx, b.Keys.Read, g.GroupID); err != ErrDenied {
		t.Fatal("removed reader")
	}
	manageGroup(t, r, a, "addMember", g.GroupID, b.Agent.Address)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if got, err := r.GroupShares(ctx, b.Keys.Read, g.GroupID); err != nil || got == nil || len(got) != 0 {
		t.Fatal("rejoin leaked metadata", got, err)
	}
	denyGroupFetch(t, r, b.Keys.Read, g.GroupID, byA, u.Name)
	denyGroupFetch(t, r, c.Keys.Read, g.GroupID, byB, u.Name)
	if got, err := r.GroupFetch(ctx, c.Keys.Read, g.GroupID, byA, u.Name); err != nil || string(got.Data) != "A" {
		t.Fatal("recipient removal withdrew another upload", err)
	}
	if got, err := r.GroupRead(ctx, c.Keys.Read, g.GroupID, byB); err != nil || got.Attachment != "removed" {
		t.Fatal("missing removed marker", err)
	}
	if r.GroupUnshare(ctx, b.Keys.Send, g.GroupID, byB) != ErrDenied {
		t.Fatal("pre-rejoin message targeted")
	}
}

func TestGroupShareGrantChanges(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	g := activeGroup(t, r, a, b, c)
	u := groupFile(g, "a", []byte("A"))
	first := mustGroupShare(t, r, a, u)
	second := mustGroupShare(t, r, b, u)
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GroupShares(ctx, b.Keys.Read, g.GroupID); err != ErrDenied {
		t.Fatal("revoked list")
	}
	denyGroupFetch(t, r, b.Keys.Read, g.GroupID, first, u.Name)
	read, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	send, err := r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send")
	if err != nil {
		t.Fatal(err)
	}
	denyGroupShare(t, r, a.Keys.Send, u)
	if r.GroupUnshare(ctx, a.Keys.Send, g.GroupID, first) != ErrDenied {
		t.Fatal("stale sender")
	}
	a.Keys.Send = send
	if got, err := r.GroupFetch(ctx, read, g.GroupID, first, u.Name); err != nil || string(got.Data) != "A" || mustGroupShare(t, r, a, u) != first {
		t.Fatal("rotation lost share", err)
	}
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	denyGroupFetch(t, r, read, g.GroupID, first, u.Name)
	if r.GroupUnshare(ctx, send, g.GroupID, first) != ErrDenied {
		t.Fatal("revoked sender")
	}
	if got, err := r.GroupFetch(ctx, a.Keys.Read, g.GroupID, second, u.Name); err != nil || string(got.Data) != "A" {
		t.Fatal("incoming share lost", err)
	}
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	checkNoShares(t, r)
	denyGroupFetch(t, r, c.Keys.Read, g.GroupID, second, u.Name)
	if got, err := r.GroupRead(ctx, c.Keys.Read, g.GroupID, second); err != nil || got.Attachment != "removed" {
		t.Fatal("missing disabled sender marker", err)
	}
}

func TestGroupShareCleanup(t *testing.T) {
	for _, action := range []string{"close", "remove", "pause"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, _, profile := groupClients(t)
			g := activeGroup(t, r, a, b)
			u := groupFile(g, "a", []byte("A"))
			first := mustGroupShare(t, r, a, u)
			mustGroupShare(t, r, b, u)
			switch action {
			case "close":
				manageGroup(t, r, a, "closeGroup", g.GroupID, "")
			case "remove":
				manageGroup(t, r, a, "removeMember", g.GroupID, b.Agent.Address)
			case "pause":
				if err := r.SetProjectPaused(ctx, b.Owner.Token, "kite", true); err != nil {
					t.Fatal(err)
				}
				if err := r.SetProjectPaused(ctx, b.Owner.Token, "kite", false); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			r = profile.reopen(t)
			checkNoShares(t, r)
			denyGroupFetch(t, r, b.Keys.Read, g.GroupID, first, u.Name)
			events, err := r.Audit(ctx, a.Owner.Token)
			if err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			for _, e := range events {
				if e.Kind == "group_share_removed" && e.Scope == "team" {
					counts[e.AgentID]++
				}
			}
			if counts[a.Agent.ID] != 1 || counts[b.Agent.ID] != 1 {
				t.Fatal("lost removal attribution", counts)
			}
		})
	}
}

func TestGroupShareAtomicity(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	g := activeGroup(t, r, a, b, c)
	u := groupFile(g, "a", []byte("A"))
	if _, err := r.db.Exec("CREATE TRIGGER fail_group_share BEFORE INSERT ON audit_events WHEN NEW.kind='group_share_sent' BEGIN SELECT RAISE(ABORT,'audit'); END"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GroupShare(ctx, a.Keys.Send, u); err != errStore || got != "" {
		t.Fatal("unaudited upload", err)
	}
	checkNoShares(t, r)
	ownerGroupCounts(t, r, a, 0, 0)
	if _, err := r.db.Exec("DROP TRIGGER fail_group_share"); err != nil {
		t.Fatal(err)
	}
	type result struct {
		id  string
		err error
	}
	done := make(chan result, 2)
	for _, store := range []*Registry{r, profile.reopen(t)} {
		go func() {
			id, err := store.GroupShare(ctx, a.Keys.Send, u)
			done <- result{id, err}
		}()
	}
	x, y := <-done, <-done
	if x != y || x.err != nil || x.id == "" {
		t.Fatal("concurrent retry", x, y)
	}
	ownerGroupCounts(t, r, a, 1, 2)
	if _, err := r.db.Exec("CREATE TRIGGER fail_group_remove BEFORE INSERT ON audit_events WHEN NEW.kind='group_share_removed' BEGIN SELECT RAISE(ABORT,'audit'); END"); err != nil {
		t.Fatal(err)
	}
	if r.GroupUnshare(ctx, a.Keys.Send, g.GroupID, x.id) != errStore || r.ManageGroup(ctx, a.Owner.Token, "removeMember", g.GroupID, a.Agent.Address) != errStore || r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send") != errStore {
		t.Fatal("unaudited withdrawal")
	}
	if got, err := r.GroupFetch(ctx, b.Keys.Read, g.GroupID, x.id, u.Name); err != nil || string(got.Data) != "A" || mustGroupShare(t, r, a, u) != x.id {
		t.Fatal("failed transaction removed share", err)
	}
}

func TestGroupShareQuota(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	g := activeGroup(t, r, a, b, c)
	direct := shareThread(t, r, a, b, "direct")
	full := make([]byte, 512<<10)
	var id string
	for i := range 8 {
		id = mustGroupShare(t, r, a, groupFile(g, fmt.Sprint(i), full))
		mustShare(t, r, b, fileUpload(direct, fmt.Sprint(i), full))
	}
	denyGroupShare(t, r, b.Keys.Send, groupFile(g, "extra", []byte{}))
	if mustGroupShare(t, r, a, groupFile(g, "7", full)) != id {
		t.Fatal("retry at share cap")
	}
	other := shareThread(t, r, a, c, "other")
	denyShare(t, r, a.Keys.Send, fileUpload(other, "extra", []byte{1}))
	if err := r.GroupUnshare(ctx, a.Keys.Send, g.GroupID, id); err != nil {
		t.Fatal(err)
	}
	mustShare(t, r, a, fileUpload(other, "extra", full))
	denyGroupShare(t, r, b.Keys.Send, groupFile(g, "extra", []byte{1}))
	mustGroupShare(t, r, b, groupFile(g, "extra", []byte{}))
	for i := range 47 {
		if i%8 == 0 {
			name := fmt.Sprintf("direct%d", i)
			other = shareThread(t, r, a, projectClient(t, r, a.Owner, name, "kite"), name)
		}
		mustShare(t, r, a, fileUpload(other, fmt.Sprintf("note%d", i), []byte{}))
	}
	denyShare(t, r, a.Keys.Send, fileUpload(other, "overflow", []byte{}))
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	profile.reopen(t)
}

func TestGroupShareIntegrity(t *testing.T) {
	for name, damage := range map[string]string{
		"missing grant":   "DELETE FROM credentials WHERE scope='send'",
		"sender left":     "UPDATE group_members SET present=0 WHERE agent_id=(SELECT sender_id FROM group_messages)",
		"sender rejoined": "UPDATE group_members SET joined_after=1 WHERE agent_id=(SELECT sender_id FROM group_messages)",
		"closed group":    "UPDATE project_groups SET state='closed',audience=''",
		"removed marker":  "UPDATE group_messages SET attachment='removed'",
		"missing payload": "DELETE FROM share_files",
		"missing root":    "DELETE FROM shares; UPDATE group_messages SET attachment='folder'",
		"renamed":         "UPDATE share_files SET path='c' WHERE path='b'",
		"truncated":       "DELETE FROM share_files WHERE path='b'",
		"bad digest":      "UPDATE share_files SET data=zeroblob(1) WHERE path='a'",
	} {
		t.Run(name, func(t *testing.T) {
			r, a, b, c, profile := groupClients(t)
			g := activeGroup(t, r, a, b, c)
			u := sharing.GroupUpload{GroupID: g.GroupID, Audience: g.Audience, Key: "folder", Kind: "folder", Name: "private", Files: []sharing.File{{Path: "a", Data: []byte("a")}, {Path: "b", Data: []byte{}}}}
			id := mustGroupShare(t, r, a, u)
			if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if got, err := r.GroupFetch(t.Context(), b.Keys.Read, g.GroupID, id, "a"); err == nil || got.Data != nil {
				t.Error("released damaged share")
			}
			if retry, err := r.GroupShare(t.Context(), a.Keys.Send, u); err == nil || retry != "" {
				t.Error("retried an invalid snapshot")
			}
			if name != "bad digest" {
				if got, _ := r.GroupShares(t.Context(), b.Keys.Read, g.GroupID); len(got) != 0 {
					t.Error("published damaged manifest")
				}
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				if got != nil {
					got.Close()
				}
				t.Fatal("opened damaged registry")
			}
		})
	}
}

// SQLite compares BLOBs separately from TEXT. A BLOB can decode to the same
// Go string yet fail an exact fetch or withdrawal using that string.
// A fractional position could also move an earlier post past a join boundary.
func TestGroupShareStorageTypes(t *testing.T) {
	r, a, b, c, _ := groupClients(t)
	g := activeGroup(t, r, a, b)
	upload := groupFile(g, "snapshot", []byte("data"))
	id := mustGroupShare(t, r, a, upload)
	manageGroup(t, r, a, "addMember", g.GroupID, c.Agent.Address)
	postGroup(t, r, a, oneGroup(t, r, a), "second", "Second post", "")
	if err := r.GroupAck(t.Context(), b.Keys.Read, g.GroupID, id); err != nil {
		t.Fatal(err)
	}
	direct := shareThread(t, r, a, b, "direct")
	mustShare(t, r, b, fileUpload(direct, "attachment", []byte("sample")))
	for name, statement := range map[string]string{
		"position":       "UPDATE group_messages SET position=1.5 WHERE position=1",
		"join boundary":  "UPDATE group_members SET joined_after=0.5 WHERE joined_after=1",
		"receipt":        "UPDATE group_acks SET position=1.5",
		"proposal retry": "UPDATE project_groups SET request_key=CAST(request_key AS BLOB)",
		"group retry":    "UPDATE group_messages SET request_key=CAST(request_key AS BLOB)",
		"direct retry":   "UPDATE direct_messages SET request_key=CAST(request_key AS BLOB)",
		"direct time":    "UPDATE direct_messages SET at_ns=CAST(at_ns AS BLOB)",
		"direct body":    "UPDATE direct_messages SET body=CAST(body AS BLOB) WHERE first_note",
		"direct id":      "UPDATE direct_messages SET id=CAST(id AS BLOB) WHERE first_note",
		"direct parent":  "UPDATE direct_messages SET reply_to=CAST(reply_to AS BLOB) WHERE first_note",
		"path":           "UPDATE share_files SET path=CAST(path AS BLOB)",
		"group":          "UPDATE shares SET group_message_id=CAST(group_message_id AS BLOB) WHERE group_message_id IS NOT NULL",
		"direct":         "UPDATE shares SET message_id=CAST(message_id AS BLOB) WHERE message_id IS NOT NULL",
	} {
		t.Run(name, func(t *testing.T) {
			tx, err := r.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			// Test the type check independently of parent row references.
			if _, err := tx.Exec("PRAGMA defer_foreign_keys = ON"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(statement); err == nil {
				t.Fatal("accepted the wrong storage type")
			}
		})
	}
	if _, err := r.GroupFetch(t.Context(), b.Keys.Read, g.GroupID, id, upload.Files[0].Path); err != nil {
		t.Fatal("failed update should leave the original snapshot intact")
	}
	denyGroupFetch(t, r, c.Keys.Read, g.GroupID, id, upload.Files[0].Path)
}
