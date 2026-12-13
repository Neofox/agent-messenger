package identity

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agent-messenger/internal/sharing"
)

func shareThread(t *testing.T, r *Registry, a, b enrollment, key string) string {
	t.Helper()
	thread := releaseLink(t, r, a, b, key)
	if a.Owner.ID != b.Owner.ID {
		if err := r.DecidePair(t.Context(), b.Owner.Token, thread, "accept"); err != nil {
			t.Fatal(err)
		}
	}
	return thread
}

func fileUpload(thread, key string, data []byte) sharing.Upload {
	return sharing.Upload{ThreadID: thread, Key: key, Kind: "file", Name: "plan.txt", Files: []sharing.File{{Path: "plan.txt", Data: data}}}
}

func mustShare(t *testing.T, r *Registry, a enrollment, u sharing.Upload) string {
	t.Helper()
	id, err := r.Share(t.Context(), a.Keys.Send, u)
	if err != nil || id == "" {
		t.Fatalf("share failed: %v", err)
	}
	return id
}

func TestShareSnapshot(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	u := sharing.Upload{ThreadID: thread, Key: "patch", Kind: "folder", Name: "fixtures", Files: []sharing.File{
		{Path: "empty", Data: []byte{}}, {Path: "test/a.bin", Data: []byte{0, 255}},
	}}
	id := mustShare(t, r, a, u)
	u.Files[1].Data[1] = 1
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	denyShare(t, r, a.Keys.Send, u)
	u.Files[1].Data[1] = 255
	u.Files[1].Path = "test/b.bin"
	denyShare(t, r, a.Keys.Send, u)
	u.Files = u.Files[:1]
	denyShare(t, r, a.Keys.Send, u)
	files := []sharing.FileInfo{
		{Path: "empty", SHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{Path: "test/a.bin", Size: 2, SHA256: "06eb7d6a69ee19e5fbdf749018d3d2abfa04bcbd1365db312eb86dc7169389b8"},
	}
	want := []sharing.Manifest{{ThreadID: thread, ID: id, From: a.Agent.Address, Kind: "folder", Name: "fixtures", Files: files}}
	for _, viewer := range []enrollment{a, b} {
		got, err := r.Shares(ctx, viewer.Keys.Read, thread)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("manifest: %v %v", got, err)
		}
		for i, f := range files {
			data := [][]byte{{}, {0, 255}}[i]
			got, err := r.Fetch(ctx, viewer.Keys.Read, thread, id, f.Path)
			want := sharing.Content{ThreadID: thread, ID: id, Path: f.Path, Data: data, SHA256: f.SHA256}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("fetch: %v %v", got, err)
			}
		}
	}
	page, err := r.ClientInbox(ctx, b.Keys.Read, "notes", "")
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Attachment != "folder" || page.Items[0].Body != "" {
		t.Fatal("expected one body-free note")
	}
	if err := r.ClientAck(ctx, b.Keys.Read, thread, id); err != nil {
		t.Fatal(err)
	}
	msg, err := r.ClientRead(ctx, b.Keys.Read, thread, id)
	if err != nil || msg.Kind != "note" || msg.ReplyTo != "" || msg.Attachment != "folder" || msg.Body != "Shared a folder." {
		t.Fatal("missing generic note after acknowledgment")
	}
	view := checkView(t, r, b, a, thread, "active", "", 2)
	checkUnread(t, view, 2, 1)
	if view.Messages[1].Attachment != "folder" || view.Messages[1].Body != "Shared a folder." {
		t.Fatal("wrong owner projection")
	}
}

func denyShare(t *testing.T, r *Registry, token string, u sharing.Upload) {
	t.Helper()
	if id, err := r.Share(t.Context(), token, u); err != ErrDenied || id != "" {
		t.Fatal("expected share denial", err)
	}
}

func denyFetch(t *testing.T, r *Registry, token, thread, id, path string) {
	t.Helper()
	if got, err := r.Fetch(t.Context(), token, thread, id, path); err != ErrDenied || !reflect.DeepEqual(got, sharing.Content{}) {
		t.Fatal("expected fetch denial", err)
	}
}

func TestShareAuthority(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	third := approvedClient(t, r, a.Owner, "other")
	foreign := projectClient(t, r, a.Owner, "foreign", "kite")
	other := shareThread(t, r, a, third, "other")
	thread := startLink(t, r, a, b, "start")
	u := fileUpload(thread, "patch", []byte("a"))
	denyShare(t, r, a.Keys.Send, u)
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != nil {
		t.Fatal(err)
	}
	denyShare(t, r, b.Keys.Send, u)
	if _, err := r.Shares(ctx, b.Keys.Read, thread); err != ErrDenied {
		t.Fatal("pending share list")
	}
	if err := r.DecidePair(ctx, b.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	denyShare(t, r, a.Keys.Send, fileUpload(thread, "bad", nil))
	for _, key := range []string{a.Owner.Token, a.Keys.Read, b.Keys.Listen, third.Keys.Send, foreign.Keys.Send} {
		denyShare(t, r, key, u)
	}
	id := mustShare(t, r, a, u)
	for _, key := range []string{a.Owner.Token, a.Keys.Send, b.Keys.Listen, third.Keys.Read, foreign.Keys.Read} {
		if items, err := r.Shares(ctx, key, thread); err != ErrDenied || items != nil {
			t.Fatal("unauthorized list")
		}
		denyFetch(t, r, key, thread, id, u.Name)
	}
	denyFetch(t, r, a.Keys.Read, other, id, u.Name)
	denyFetch(t, r, b.Keys.Read, thread, id, "other.txt")
	for _, key := range []string{a.Owner.Token, a.Keys.Read, b.Keys.Send, third.Keys.Send} {
		if r.Unshare(ctx, key, thread, id) != ErrDenied {
			t.Fatal("unauthorized unshare")
		}
	}
	if r.Unshare(ctx, a.Keys.Send, other, id) != ErrDenied || r.OwnerUnshare(ctx, b.Owner.Token, thread, id) != ErrDenied || r.OwnerUnshare(ctx, a.Keys.Send, thread, id) != ErrDenied || r.OwnerUnshare(ctx, a.Owner.Token, other, id) != ErrDenied {
		t.Fatal("wrong owner, credential or thread")
	}
	if err := r.OwnerUnshare(ctx, a.Owner.Token, thread, id); err != nil {
		t.Fatal(err)
	}
	denyFetch(t, r, b.Keys.Read, thread, id, u.Name)
}

func TestShareRejectsSimulatedPair(t *testing.T) {
	r, a, b, _ := muses(t)
	thread := request(t, r, a, b, "start")
	if err := r.DecidePair(t.Context(), b.Owner.Token, thread, "accept"); err != nil {
		t.Fatal(err)
	}
	denyShare(t, r, a.Keys.Send, fileUpload(thread, "file", []byte{}))
	if _, err := r.Shares(t.Context(), b.Keys.Read, thread); err != ErrDenied {
		t.Fatal("simulated pair listed shares")
	}
}

func TestShareRetryAndWithdrawal(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	plain, err := r.SendDirect(ctx, a.Keys.Send, thread, "plain", "Shared a file.", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Unshare(ctx, a.Keys.Send, thread, plain) != ErrDenied || r.OwnerUnshare(ctx, a.Owner.Token, thread, plain) != ErrDenied {
		t.Fatal("ordinary message treated as attachment")
	}
	for _, key := range []string{"start", "plain"} {
		denyShare(t, r, a.Keys.Send, fileUpload(thread, key, []byte{}))
	}
	u := fileUpload(thread, "patch", []byte("a"))
	id := mustShare(t, r, a, u)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if mustShare(t, r, a, u) != id {
		t.Fatal("duplicate retry")
	}
	denyShare(t, r, a.Keys.Send, fileUpload(thread, "patch", []byte("b")))
	changed := u
	changed.Kind = "folder"
	denyShare(t, r, a.Keys.Send, changed)
	changed.Name = "plan2.txt"
	changed.Files = []sharing.File{{Path: "plan2.txt", Data: []byte("a")}}
	changed.Kind = "file"
	denyShare(t, r, a.Keys.Send, changed)
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "patch", "Shared a file.", ""); err != ErrDenied {
		t.Fatal("send replayed share")
	}
	if err := r.Unshare(ctx, a.Keys.Send, thread, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if r.Unshare(ctx, a.Keys.Send, thread, id) != nil || r.OwnerUnshare(ctx, a.Owner.Token, thread, id) != nil {
		t.Fatal("withdrawal retry failed")
	}
	denyShare(t, r, a.Keys.Send, u)
	denyFetch(t, r, a.Keys.Read, thread, id, u.Name)
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "patch", "Shared a file.", ""); err != ErrDenied {
		t.Fatal("send replayed removed share")
	}
	if items, err := r.Shares(ctx, b.Keys.Read, thread); err != nil || items == nil || len(items) != 0 {
		t.Fatal("withdrawn share visible")
	}
	msg, err := r.ClientRead(ctx, b.Keys.Read, thread, id)
	if err != nil || msg.Attachment != "removed" || msg.Body != "Shared a file." {
		t.Fatal("missing tombstone")
	}
	if view := checkView(t, r, a, b, thread, "active", "", 3); view.Messages[2].Attachment != "removed" {
		t.Fatal("stale owner view")
	}
	for _, tc := range []struct {
		viewer          enrollment
		name, delivered string
	}{{a, "writer", "share_sent"}, {b, "reviewer", "share_received"}} {
		events, err := r.Audit(ctx, tc.viewer.Owner.Token)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{tc.delivered, "share_removed"}
		for _, ev := range events {
			if !strings.HasPrefix(ev.Kind, "share_") {
				continue
			}
			if len(want) == 0 || ev.Kind != want[0] || ev.AgentID != tc.viewer.Agent.ID || ev.Name != tc.name || ev.Scope != "" {
				t.Fatal("incorrect or duplicate event")
			}
			want = want[1:]
		}
		if len(want) != 0 {
			t.Fatal("owner missed share event")
		}
	}
}

func TestShareQuota(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, true)
	thread := shareThread(t, r, a, b, "start")
	var last string
	for i := range 8 {
		last = mustShare(t, r, a, fileUpload(thread, fmt.Sprint(i), []byte{}))
	}
	extra := fileUpload(thread, "extra", []byte{})
	denyShare(t, r, b.Keys.Send, extra)
	if mustShare(t, r, a, fileUpload(thread, "7", []byte{})) != last {
		t.Fatal("retry failed at limit")
	}
	if err := r.Unshare(ctx, a.Keys.Send, thread, last); err != nil {
		t.Fatal(err)
	}
	mustShare(t, r, b, extra)
	if err := r.Unshare(ctx, a.Keys.Send, thread, checkView(t, r, a, b, thread, "active", "", 10).Messages[1].ID); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		if _, err := r.SendDirect(ctx, a.Keys.Send, thread, fmt.Sprintf("n%d", i), "msg", ""); err != nil {
			t.Fatal(err)
		}
	}
	mustShare(t, r, a, extra)
	denyShare(t, r, a.Keys.Send, fileUpload(thread, "above", []byte{}))
}

func TestShareProfileQuota(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	a := approvedClient(t, r, owners[0], "writer")
	var thread string
	upload := func(i int, data []byte) sharing.Upload {
		name := fmt.Sprintf("t%d", i/8)
		if i%8 == 0 {
			thread = shareThread(t, r, a, approvedClient(t, r, a.Owner, name), name)
		}
		return fileUpload(thread, fmt.Sprint(i), data)
	}
	var id string
	var u sharing.Upload
	for i := range 16 {
		u = upload(i, make([]byte, 512<<10))
		id = mustShare(t, r, a, u)
	}
	next := upload(16, []byte{1})
	denyShare(t, r, a.Keys.Send, next)
	if err := r.OwnerUnshare(ctx, a.Owner.Token, u.ThreadID, id); err != nil {
		t.Fatal(err)
	}
	mustShare(t, r, a, next)
	for i := 17; i < 65; i++ {
		mustShare(t, r, a, upload(i, []byte{}))
	}
	next = upload(65, []byte{})
	denyShare(t, r, a.Keys.Send, next)
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "household", true); err != nil {
		t.Fatal(err)
	}
	checkNoShares(t, r)
}

func checkNoShares(t *testing.T, r *Registry) {
	t.Helper()
	var n int
	if err := r.db.QueryRow("SELECT (SELECT count(*) FROM shares) + (SELECT count(*) FROM share_files)").Scan(&n); err != nil || n != 0 {
		t.Fatal("share data left behind", err)
	}
}

func TestShareGrantChanges(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	u := fileUpload(thread, "file", []byte("a"))
	id := mustShare(t, r, a, u)
	reverse := mustShare(t, r, b, u)
	if err := r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "read"); err != nil {
		t.Fatal(err)
	}
	denyFetch(t, r, b.Keys.Read, thread, id, u.Name)
	if _, err := r.Shares(ctx, b.Keys.Read, thread); err != ErrDenied {
		t.Fatal("revoked list")
	}
	read, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	send, err := r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send")
	if err != nil {
		t.Fatal(err)
	}
	denyShare(t, r, a.Keys.Send, u)
	if r.Unshare(ctx, a.Keys.Send, thread, id) != ErrDenied {
		t.Fatal("stale send grant")
	}
	if _, err := r.Fetch(ctx, read, thread, id, u.Name); err != nil {
		t.Fatal("rotation removed share", err)
	}
	a.Keys.Send = send
	if mustShare(t, r, a, u) != id {
		t.Fatal("rotation broke retry")
	}
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	denyFetch(t, r, read, thread, id, u.Name)
	if r.Unshare(ctx, send, thread, id) != ErrDenied || r.OwnerUnshare(ctx, a.Owner.Token, thread, id) != nil {
		t.Fatal("wrong withdrawal authority")
	}
	events, err := r.Audit(ctx, b.Owner.Token)
	if err != nil || events[len(events)-1].Kind != "share_removed" {
		t.Fatal("peer owner missed removal")
	}
	if _, err := r.Fetch(ctx, a.Keys.Read, thread, reverse, u.Name); err != nil {
		t.Fatal("revoke removed incoming share", err)
	}
	send, err = r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send")
	if err != nil {
		t.Fatal(err)
	}
	denyShare(t, r, send, u)
	if err := r.OwnerUnshare(ctx, b.Owner.Token, thread, reverse); err != nil {
		t.Fatal(err)
	}
	checkNoShares(t, r)
}

func TestShareCleanupOnClosure(t *testing.T) {
	for _, name := range []string{"disconnect", "disable", "pause"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, profile := linkClients(t, false)
			thread := shareThread(t, r, a, b, "start")
			u := fileUpload(thread, "file", []byte("a"))
			id := mustShare(t, r, a, u)
			mustShare(t, r, b, u)
			var err error
			switch name {
			case "disconnect":
				err = r.DecidePair(ctx, b.Owner.Token, thread, "disconnect")
			case "disable":
				err = r.Disable(ctx, b.Owner.Token, b.Agent.ID)
			case "pause":
				if err = r.SetProjectPaused(ctx, b.Owner.Token, "household", true); err == nil {
					err = r.SetProjectPaused(ctx, b.Owner.Token, "household", false)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			r = profile.reopen(t)
			checkNoShares(t, r)
			denyShare(t, r, a.Keys.Send, u)
			denyFetch(t, r, a.Keys.Read, thread, id, u.Name)
			if r.OwnerUnshare(ctx, a.Owner.Token, thread, id) != ErrDenied {
				t.Fatal("closed-link withdrawal")
			}
		})
	}
}

func TestShareAuditRollback(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	u := fileUpload(thread, "file", []byte("a"))
	if _, err := r.db.Exec("CREATE TRIGGER fail_share BEFORE INSERT ON audit_events WHEN NEW.kind='share_received' BEGIN SELECT RAISE(ABORT, 'fail'); END"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Share(ctx, a.Keys.Send, u); err != errStore || got != "" {
		t.Fatal("exposed uncommitted share")
	}
	checkNoShares(t, r)
	checkView(t, r, b, a, thread, "active", "", 1)
	if _, err := r.db.Exec("DROP TRIGGER fail_share"); err != nil {
		t.Fatal(err)
	}
	id := mustShare(t, r, a, u)
	if _, err := r.db.Exec("CREATE TRIGGER fail_remove BEFORE INSERT ON audit_events WHEN NEW.kind='share_removed' BEGIN SELECT RAISE(ABORT, 'fail'); END"); err != nil {
		t.Fatal(err)
	}
	if err := r.Unshare(ctx, a.Keys.Send, thread, id); err != errStore {
		t.Fatal("missing audit")
	}
	if _, err := r.Fetch(ctx, b.Keys.Read, thread, id, u.Name); err != nil {
		t.Fatal("failed removal lost payload", err)
	}
}

func TestShareStorageIntegrity(t *testing.T) {
	for name, damage := range map[string]string{
		"lost send grant":      "DELETE FROM credentials WHERE scope='send'",
		"closed link":          "UPDATE pairs SET state='closed'",
		"payload on tombstone": "UPDATE direct_messages SET attachment='removed' WHERE attachment='file'",
		"missing files":        "DELETE FROM share_files",
		"unsafe path":          "UPDATE share_files SET path='../plan.txt'",
		"broken digest":        "UPDATE share_files SET data=zeroblob(1)",
	} {
		t.Run(name, func(t *testing.T) {
			r, a, b, profile := linkClients(t, false)
			thread := shareThread(t, r, a, b, "start")
			u := fileUpload(thread, "file", []byte("a"))
			id := mustShare(t, r, a, u)
			if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if got, err := r.Fetch(t.Context(), b.Keys.Read, thread, id, u.Name); err == nil || got.Data != nil {
				t.Error("damaged grant or snapshot released bytes")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				if got != nil {
					got.Close()
				}
				t.Fatal("opened damaged share storage")
			}
		})
	}
}

func TestShareCustomOwnerHandles(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "registry.db")
	r := openTestRegistry(t, path)
	owners, err := r.Bootstrap(ctx, "lisa", "eric")
	if err != nil {
		t.Fatal(err)
	}
	a := approvedClient(t, r, owners[0], "writer")
	b := approvedClient(t, r, owners[1], "reviewer")
	thread := shareThread(t, r, a, b, "start")
	u := fileUpload(thread, "file", []byte("a"))
	id := mustShare(t, r, a, u)
	check := func() {
		t.Helper()
		items, err := r.Shares(ctx, b.Keys.Read, thread)
		if err != nil || len(items) != 1 || items[0].ID != id || items[0].From != "@lisa/writer" {
			t.Error("canonical owner handle rejected", err)
		}
	}
	check()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	check()
	if mustShare(t, r, a, u) != id {
		t.Fatal("changed share ID after restart")
	}
}

func TestShareClosureAuditsEachSender(t *testing.T) {
	for _, action := range []string{"disconnect", "pause"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, _ := linkClients(t, true)
			thread := shareThread(t, r, a, b, "start")
			mustShare(t, r, b, fileUpload(thread, "b1", []byte{}))
			mustShare(t, r, a, fileUpload(thread, "a1", []byte{}))
			mustShare(t, r, b, fileUpload(thread, "b2", []byte{}))
			var err error
			if action == "disconnect" {
				err = r.DecidePair(ctx, a.Owner.Token, thread, action)
			} else {
				err = r.SetProjectPaused(ctx, a.Owner.Token, "household", true)
			}
			if err != nil {
				t.Fatal(err)
			}
			events, err := r.Audit(ctx, a.Owner.Token)
			if err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			for _, event := range events {
				if event.Kind == "share_removed" {
					counts[event.AgentID]++
				}
			}
			if counts[a.Agent.ID] != 1 || counts[b.Agent.ID] != 2 || len(counts) != 2 {
				t.Error("withdrawals attributed to the wrong terminal")
			}
			checkNoShares(t, r)
		})
	}
}

func TestShareCorruptFolder(t *testing.T) {
	for name, damage := range map[string]string{
		"truncated": "DELETE FROM share_files WHERE path='b'",
		"renamed":   "UPDATE share_files SET path='c' WHERE path='b'",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, profile := linkClients(t, false)
			thread := shareThread(t, r, a, b, "start")
			u := sharing.Upload{ThreadID: thread, Key: "folder", Kind: "folder", Name: "docs", Files: []sharing.File{
				{Path: "a", Data: []byte("known")}, {Path: "b", Data: []byte{}},
			}}
			id := mustShare(t, r, a, u)
			if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if items, err := r.Shares(ctx, b.Keys.Read, thread); err == nil || len(items) > 0 {
				t.Error("published altered manifest")
			}
			if got, err := r.Fetch(ctx, b.Keys.Read, thread, id, "a"); err == nil || got.Data != nil {
				t.Error("released file from damaged folder")
			}
			if name == "truncated" {
				u.Files = u.Files[:1]
			} else {
				u.Files[1].Path = "c"
			}
			if got, err := r.Share(ctx, a.Keys.Send, u); err == nil || got != "" {
				t.Error("accepted changed retry")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				if got != nil {
					got.Close()
				}
				t.Fatal("reopened altered folder")
			}
		})
	}
}
