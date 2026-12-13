package identity

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"agent-messenger/internal/sharing"
)

func retentionEvents(t *testing.T, r *Registry, owner Owner) []string {
	t.Helper()
	events, err := r.Audit(t.Context(), owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range events {
		if e.Kind == "retention_changed" || e.Kind == "content_expired" {
			if e.AgentID != "" || e.Name != "" || e.Scope != "" {
				t.Fatalf("unexpected event details: %+v", e)
			}
			kinds = append(kinds, e.Kind)
		}
	}
	return kinds
}

func TestRetentionPolicy(t *testing.T) {
	ctx := t.Context()
	r, owners, profile := profileRegistry(t)
	defaults := Retention{Messages: "30d", Files: "7d"}
	token := owners[0].Token
	if got, err := r.Retention(ctx, token); err != nil || got != defaults {
		t.Fatalf("default periods: %+v, %v", got, err)
	}
	for _, period := range []string{"1d", "7d", "30d", "90d", "forever"} {
		if !(Retention{Messages: period, Files: period}).Valid() {
			t.Fatalf("rejected %q", period)
		}
	}
	for _, bad := range []string{"", "0d", "01d", "1D", "2d", "90d ", "Forever"} {
		for _, p := range []Retention{{Messages: bad, Files: "7d"}, {Messages: "1d", Files: bad}} {
			if p.Valid() || r.SetRetention(ctx, token, p) != ErrDenied {
				t.Fatalf("accepted %+v", p)
			}
		}
	}
	policy := Retention{Messages: "forever", Files: "90d"}
	demo, a, _, _ := muses(t)
	if _, err := demo.Retention(ctx, a.Owner.Token); err != ErrDenied || demo.SetRetention(ctx, a.Owner.Token, policy) != ErrDenied {
		t.Fatal("demo allowed retention")
	}
	if _, err := r.Retention(ctx, "unknown"); err != ErrDenied || r.SetRetention(ctx, "unknown", policy) != ErrDenied {
		t.Fatal("retention allowed without owner credentials")
	}
	if err := r.SetRetention(ctx, token, policy); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRetention(ctx, token, policy); err != ErrDenied {
		t.Fatal("accepted unchanged retention")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if got, err := r.Retention(ctx, token); err != nil || got != policy {
		t.Fatalf("lost settings: %+v, %v", got, err)
	}
	if got, err := r.Retention(ctx, owners[1].Token); err != nil || got != defaults {
		t.Fatalf("changed another owner: %+v, %v", got, err)
	}
	if events := retentionEvents(t, r, owners[0]); len(events) != 1 || events[0] != "retention_changed" {
		t.Fatal(events)
	}
	if events := retentionEvents(t, r, owners[1]); len(events) != 0 {
		t.Fatal(events)
	}
}

func TestRetentionDeadline(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	first := checkView(t, r, a, b, thread, "active", "", 1).Messages[0]
	now := first.At.Add(30*24*time.Hour - time.Nanosecond)
	r.now = func() time.Time { return now }
	pinned := r.WithRetentionTime(ctx)
	if err := r.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Nanosecond)
	if got, err := r.ClientRead(pinned, b.Keys.Read, thread, first.ID); err != nil || got.Body != firstNote {
		t.Fatalf("expired early: %+v %v", got, err)
	}
	if err := r.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := r.db.QueryRow("SELECT body FROM direct_messages WHERE id = ?", first.ID).Scan(&body); err != nil || body != "" {
		t.Fatal("idle expiration left the body", err)
	}
	if got, err := r.ClientRead(ctx, b.Keys.Read, thread, first.ID); err != ErrDenied || got != (ClientMessage{}) {
		t.Fatalf("known ID after deadline: %+v %v", got, err)
	}
}

func TestRetentionPolicyAuditTime(t *testing.T) {
	r, a, b, _ := linkClients(t, false)
	shareThread(t, r, a, b, "opening")
	now := r.now().Add(2 * 24 * time.Hour)
	r.now = func() time.Time { return now }
	ctx := r.WithRetentionTime(t.Context())
	cutoff := now
	// The service pins the deadline before checking the owner version.
	now = now.Add(time.Millisecond)
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "7d"}); err != nil {
		t.Fatal(err)
	}
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil || len(events) < 2 {
		t.Fatal("missing policy history", err)
	}
	changed, expired := events[len(events)-2], events[len(events)-1]
	if changed.Kind != "retention_changed" || expired.Kind != "content_expired" ||
		!changed.At.Equal(cutoff) || !expired.At.Equal(cutoff) {
		t.Fatal("the change and its immediate expiration should use the same operation time")
	}
}

func TestRetentionDirect(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	first := checkView(t, r, a, b, thread, "active", "", 1).Messages[0]
	reply, err := r.SendDirect(ctx, b.Keys.Send, thread, "reply", "still here", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	old, err := r.SendDirect(ctx, a.Keys.Send, thread, "old", "gone", reply)
	if err != nil {
		t.Fatal(err)
	}
	now := first.At.Add(23 * time.Hour)
	r.now = func() time.Time { return now }
	if id, err := r.SendDirect(ctx, a.Keys.Send, thread, "old", "gone", reply); err != nil || id != old {
		t.Fatal("lost live retry")
	}
	if r.ClientAck(ctx, b.Keys.Read, thread, first.ID) != nil || r.MarkOwnerRead(ctx, b.Owner.Token, thread, first.ID) != nil {
		t.Fatal("acknowledgement failed")
	}
	now = first.At.Add(24 * time.Hour)
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "forever"}); err != nil {
		t.Fatal(err)
	}
	var bodies int
	if err := r.db.QueryRow("SELECT count(*) FROM direct_messages WHERE body <> ''").Scan(&bodies); err != nil || bodies != 1 {
		t.Fatal("shortening did not expire immediately", bodies, err)
	}
	view := checkView(t, r, b, a, thread, "active", "", 3)
	checkUnread(t, view, 0, 0)
	checkUnread(t, checkView(t, r, a, b, thread, "active", "", 3), 1, 1)
	for _, i := range []int{0, 2} {
		want := first
		want.Body = ""
		if i == 2 {
			want.ID = old
		}
		if view.Messages[i] != want {
			t.Fatalf("placeholder: %+v", view.Messages[i])
		}
		denyInboxAfter(t, r, b.Keys.Read, "all", want.ID)
		denyHistoryAndSent(t, r, a.Keys.Read, thread, want.ID)
		if r.ClientAck(ctx, b.Keys.Read, thread, want.ID) != ErrDenied || r.MarkOwnerRead(ctx, b.Owner.Token, thread, want.ID) != ErrDenied {
			t.Fatal("advanced progress through expired post")
		}
	}
	checkInboxPage(t, r, b, "all", "", nil, "", 0)
	checkHistory(t, r, b.Keys.Read, thread, "", []HistoryItem{{ThreadID: thread, ID: reply, From: b.Agent.Address, To: a.Agent.Address, Type: "message", Kind: "reply", ReplyTo: first.ID, At: first.At}}, "", 0)
	if got, err := r.ClientRead(ctx, a.Keys.Read, thread, reply); err != nil || got.Body != "still here" || got.ReplyTo != first.ID {
		t.Fatal("lost live reply", got, err)
	}
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "new", "late", old); err != ErrDenied {
		t.Fatal("new reply to expired post")
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "old", "gone", reply); err != ErrDenied {
		t.Fatal("replayed expired message")
	}
	if _, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "start", firstNote); err != ErrDenied {
		t.Fatal("replayed expired first note")
	}
	checkNotices(t, r, a, "", []ContactNotice{{ThreadID: thread, Peer: b.Agent.Address}}, "", 0)
	if !slices.Equal(retentionEvents(t, r, a.Owner), []string{"retention_changed", "content_expired"}) ||
		!slices.Equal(retentionEvents(t, r, b.Owner), []string{"content_expired"}) {
		t.Fatal("wrong owner notifications")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	var reads int
	if err := r.db.QueryRow("SELECT (SELECT count(*) FROM owner_reads) + (SELECT count(*) FROM client_acks)").Scan(&reads); err != nil || reads != 2 {
		t.Fatal("lost historical receipts", err)
	}
	for i := 3; i < 50; i++ {
		if _, err := r.SendDirect(ctx, a.Keys.Send, thread, strconv.Itoa(i), "live", reply); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "later", "live", ""); err != nil {
		t.Fatal("expired posts blocked a new send")
	}
}

func TestRetentionHeld(t *testing.T) {
	for _, stage := range []string{"proposed", "released", "withdrawn"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, profile := linkClients(t, false)
			id := startLink(t, r, a, b, "held")
			owner, decision := a.Owner, "allow"
			if stage == "released" {
				if err := r.DecidePair(ctx, a.Owner.Token, id, "allow"); err != nil {
					t.Fatal(err)
				}
				owner, decision = b.Owner, "accept"
			} else if stage == "withdrawn" {
				if err := r.DecidePair(ctx, a.Owner.Token, id, "withdraw"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := r.Audit(ctx, b.Owner.Token)
			if err != nil {
				t.Fatal(err)
			}
			deadline := r.now().Add(30 * 24 * time.Hour)
			r.now = func() time.Time { return deadline }
			if err := r.DecidePair(ctx, owner.Token, id, decision); err != ErrDenied {
				t.Fatal("decision accepted after deadline", err)
			}
			var state, body string
			if err := r.db.QueryRow("SELECT state, body FROM pairs JOIN direct_messages ON thread_id = pairs.id").Scan(&state, &body); err != nil || state != "closed" || body != "" {
				t.Fatal("denied operation lost expiry", err)
			}
			after, err := r.Audit(ctx, b.Owner.Token)
			if err != nil {
				t.Fatal(err)
			}
			if stage == "released" {
				if len(after) != len(before)+1 || after[len(before)].Kind != "content_expired" {
					t.Fatal("missing visible expiry")
				}
			} else if !slices.Equal(before, after) {
				t.Fatal("leaked a proposal")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			r = profile.reopen(t)
			expectLinks(t, r, a)
			if _, err := r.ClientStart(ctx, a.Keys.Send, b.Agent.Address, "held", firstNote); err != ErrDenied {
				t.Fatal("reused stale proposal key")
			}
			startLink(t, r, a, b, "fresh")
		})
	}
}

func TestRetentionGroup(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	g := activeGroup(t, r, a, b)
	first := postGroup(t, r, a, g, "one", "old", "")
	old := postGroup(t, r, b, g, "two", "more", first)
	if err := r.GroupAck(ctx, b.Keys.Read, g.GroupID, first); err != nil {
		t.Fatal(err)
	}
	manageGroup(t, r, a, "markGroupRead", g.GroupID, first)
	now := r.now().Add(12 * time.Hour)
	r.now = func() time.Time { return now }
	reply := postGroup(t, r, a, g, "three", "live", old)
	now = now.Add(30*24*time.Hour - 12*time.Hour)
	denyGroupTarget(t, r, a.Keys.Read, g.GroupID, old)
	denyPost(t, r, a.Keys.Send, g, "one", "old", "")
	denyPost(t, r, a.Keys.Send, g, "late", "late", old)
	if err := r.ManageGroup(ctx, a.Owner.Token, "markGroupRead", g.GroupID, old); err != ErrDenied {
		t.Fatal("marked an expired post")
	}
	view := ownerGroupCounts(t, r, a, 1, 1)
	if len(view.Messages) != 3 || view.Messages[1].ID != old || view.Messages[1].From != b.Agent.Address ||
		view.Messages[1].ReplyTo != "" || view.Messages[1].Body != "" || view.Messages[2].ReplyTo != old {
		t.Fatalf("bad group timeline: %+v", view.Messages)
	}
	if got, err := r.GroupHistory(ctx, a.Keys.Read, g.GroupID, ""); err != nil || len(got.Items) != 1 || got.Items[0].ID != reply {
		t.Fatal("history", got, err)
	}
	if got, err := r.GroupInbox(ctx, b.Keys.Read, g.GroupID, ""); err != nil || len(got.Items) != 1 || got.Items[0].ID != reply {
		t.Fatal("inbox", got, err)
	}
	manageGroup(t, r, a, "addMember", g.GroupID, c.Agent.Address)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	denyGroupTarget(t, r, c.Keys.Read, g.GroupID, reply)
	g = oneGroup(t, r, c)
	for i := 3; i < 50; i++ {
		postGroup(t, r, a, g, strconv.Itoa(i), "another", "")
	}
	postGroup(t, r, a, g, "later", "another", "")
}

func TestRetentionFiles(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	g := activeGroup(t, r, a, b)
	thread := shareThread(t, r, a, b, "contact")
	upload := sharing.Upload{ThreadID: thread, Key: "folder", Kind: "folder", Name: "reports",
		Files: []sharing.File{{Path: "a/note", Data: []byte("private")}}}
	folder := mustShare(t, r, a, upload)
	for i := range 7 {
		mustShare(t, r, b, fileUpload(thread, strconv.Itoa(i), []byte("private")))
	}
	extra := fileUpload(thread, "extra", []byte("more"))
	denyShare(t, r, a.Keys.Send, extra)
	groupUpload := groupFile(g, "file", []byte("private"))
	file := mustGroupShare(t, r, a, groupUpload)
	now := r.now().Add(7*24*time.Hour - time.Nanosecond)
	r.now = func() time.Time { return now }
	if _, err := r.Fetch(ctx, b.Keys.Read, thread, folder, "a/note"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Nanosecond)
	// A period extension must first enforce the old file deadlines.
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"forever", "forever"}); err != nil {
		t.Fatal(err)
	}
	checkNoShares(t, r)
	denyGroupFetch(t, r, b.Keys.Read, g.GroupID, file, "private")
	denyFetch(t, r, b.Keys.Read, thread, folder, "a/note")
	denyGroupShare(t, r, a.Keys.Send, groupUpload)
	denyShare(t, r, a.Keys.Send, upload)
	if got, err := r.ClientRead(ctx, b.Keys.Read, thread, folder); err != nil || got.Attachment != "removed" || got.Body != "Shared a folder." {
		t.Fatal("missing removed folder marker", got, err)
	}
	if got, err := r.GroupRead(ctx, b.Keys.Read, g.GroupID, file); err != nil || got.Attachment != "removed" || got.Body != "Shared a file." {
		t.Fatal("missing removed file marker", got, err)
	}
	if events := retentionEvents(t, r, a.Owner); !slices.Equal(events, []string{"content_expired", "retention_changed"}) {
		t.Fatal(events)
	}
	extraID := mustShare(t, r, a, extra)
	newFile := mustGroupShare(t, r, b, groupFile(g, "new", []byte("new")))
	now = now.Add(100 * 24 * time.Hour)
	if _, err := r.Fetch(ctx, a.Keys.Read, thread, extraID, "plan.txt"); err != nil {
		t.Fatal("forever file expired", err)
	}
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"90d", "forever"}); err != nil {
		t.Fatal(err)
	}
	checkNoShares(t, r)
	denyGroupTarget(t, r, a.Keys.Read, g.GroupID, newFile)
	group := ownerGroupCounts(t, r, a, 0, 0)
	if len(group.Messages) != 2 || group.Messages[1].Body != "" || group.Messages[1].Attachment != "" {
		t.Fatal("expired group attachment", group.Messages)
	}
	view := checkView(t, r, a, b, thread, "active", "", 10)
	if view.Messages[9].ID != extraID || view.Messages[9].Attachment != "" || view.Messages[9].Body != "" {
		t.Fatal("expired direct attachment", view.Messages[9])
	}
}

func TestRetentionHouseholdFiles(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "contact")
	if err := r.SetRetention(ctx, b.Owner.Token, Retention{"forever", "1d"}); err != nil {
		t.Fatal(err)
	}
	one := mustShare(t, r, a, fileUpload(thread, "one", []byte("keep")))
	two := mustShare(t, r, b, fileUpload(thread, "two", []byte("remove")))
	deadline := r.now().Add(24 * time.Hour)
	r.now = func() time.Time { return deadline }
	denyFetch(t, r, a.Keys.Read, thread, two, "plan.txt")
	if got, err := r.Shares(ctx, b.Keys.Read, thread); err != nil || len(got) != 1 || got[0].ID != one {
		t.Fatal("recipient changed sender file policy", got, err)
	}
	if !slices.Equal(retentionEvents(t, r, a.Owner), []string{"content_expired"}) ||
		!slices.Equal(retentionEvents(t, r, b.Owner), []string{"retention_changed", "content_expired"}) {
		t.Fatal("missing cross-owner effect")
	}
}

func TestRetentionStartup(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, profile := groupClients(t)
	old := time.Now().Add(-31 * 24 * time.Hour)
	r.now = func() time.Time { return old }
	g := activeGroup(t, r, a, b)
	postGroup(t, r, a, g, "post", "private", "")
	shareThread(t, r, a, b, "direct")
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "kite", true); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	var count int
	if err := r.db.QueryRow("SELECT (SELECT count(*) FROM direct_messages WHERE body = '') + (SELECT count(*) FROM group_messages WHERE body = '')").Scan(&count); err != nil || count != 2 {
		t.Fatal("startup missed closed or disabled content", count, err)
	}
	if events := retentionEvents(t, r, a.Owner); !slices.Equal(events, []string{"content_expired"}) {
		t.Fatal(events)
	}
}

func TestRetentionRollback(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	thread := shareThread(t, r, a, b, "start")
	id := mustShare(t, r, a, fileUpload(thread, "share", []byte("private")))
	if _, err := r.db.Exec("CREATE TRIGGER fail_expiry BEFORE INSERT ON audit_events WHEN NEW.kind='content_expired' BEGIN SELECT RAISE(ABORT, 'fail'); END"); err != nil {
		t.Fatal(err)
	}
	now := r.now().Add(24 * time.Hour)
	r.now = func() time.Time { return now }
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "1d"}); err != errStore {
		t.Fatal("lost audit on policy change", err)
	}
	if got, err := r.Retention(ctx, a.Owner.Token); err != nil || got != (Retention{"30d", "7d"}) || len(retentionEvents(t, r, a.Owner)) != 0 {
		t.Fatal("partial policy change", got, err)
	}
	now = now.Add(29 * 24 * time.Hour)
	if got, err := r.ClientRead(ctx, b.Keys.Read, thread, id); err != errStore || got != (ClientMessage{}) {
		t.Fatal("failed cleanup served stale data", got, err)
	}
	var count int
	if err := r.db.QueryRow("SELECT (SELECT count(*) FROM direct_messages WHERE body <> '') + (SELECT count(*) FROM share_files)").Scan(&count); err != nil || count != 3 {
		t.Fatal("partial cleanup", count, err)
	}
	if _, err := r.db.Exec("DROP TRIGGER fail_expiry"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"forever", "forever"}); err != nil {
		t.Fatal(err)
	}
	checkNoShares(t, r)
	if _, err := r.ClientRead(ctx, b.Keys.Read, thread, id); err != ErrDenied {
		t.Fatal("resurrected content", err)
	}
}

func TestRetentionDeniedUpload(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := linkClients(t, false)
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "forever"}); err != nil {
		t.Fatal(err)
	}
	thread := shareThread(t, r, a, b, "contact")
	for i := range 8 {
		mustShare(t, r, b, fileUpload(thread, strconv.Itoa(i), []byte("keep")))
	}
	deadline := r.now().Add(24 * time.Hour)
	r.now = func() time.Time { return deadline }
	// The upload inserts the message before checking quota. Its rollback
	// must preserve the sweep but release this failed attempt's key.
	denyShare(t, r, b.Keys.Send, fileUpload(thread, "extra", []byte("extra")))
	var total, expired int
	if err := r.db.QueryRow("SELECT count(*), sum(body = '') FROM direct_messages").Scan(&total, &expired); err != nil || total != 9 || expired != 1 {
		t.Fatal("partial upload or lost expiry", total, expired, err)
	}
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "extra", "instead", ""); err != nil {
		t.Fatal("denial reserved upload key", err)
	}
}
