package identity

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func groupClients(t *testing.T) (*Registry, enrollment, enrollment, enrollment, testProfile) {
	t.Helper()
	r, owners, profile := profileRegistry(t)
	return r, projectClient(t, r, owners[0], "writer", "kite"), projectClient(t, r, owners[0], "reader", "kite"), projectClient(t, r, owners[0], "other", "kite"), profile
}

func proposeGroup(t *testing.T, r *Registry, a enrollment, name, key string, peers ...enrollment) string {
	t.Helper()
	var addresses []string
	for _, p := range peers {
		addresses = append(addresses, p.Agent.Address)
	}
	id, err := r.GroupStart(t.Context(), a.Keys.Send, name, key, addresses)
	if err != nil || id == "" {
		t.Fatalf("propose %s: %v", name, err)
	}
	return id
}

func manageGroup(t *testing.T, r *Registry, a enrollment, kind, id, target string) {
	t.Helper()
	if err := r.ManageGroup(t.Context(), a.Owner.Token, kind, id, target); err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
}

func oneGroup(t *testing.T, r *Registry, a enrollment) ClientGroup {
	t.Helper()
	groups, err := r.ClientGroups(t.Context(), a.Keys.Read)
	if err != nil || len(groups) != 1 {
		t.Fatalf("expected one group, got %d: %v", len(groups), err)
	}
	return groups[0]
}

func TestGroupConsent(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	id := proposeGroup(t, r, a, "team", "start", b, c)
	members := []string{c.Agent.Address, b.Agent.Address, a.Agent.Address}
	if g := oneGroup(t, r, a); g.GroupID != id || g.State != "pending" || g.Name != "team" || g.Project != "kite" || g.Unread != 0 || g.Audience != "" || !slices.Equal(g.Members, members) {
		t.Fatal("wrong proposal", g)
	}
	if groups, err := r.ClientGroups(ctx, b.Keys.Read); err != nil || groups == nil || len(groups) != 0 {
		t.Fatal("pending roster leaked")
	}
	if groups, err := r.OwnerGroups(ctx, a.Owner.Token); err != nil || len(groups) != 1 || groups[0].Proposer != a.Agent.Address || groups[0].Messages == nil || !slices.Equal(groups[0].Members, members) {
		t.Fatal("owner proposal", groups, err)
	}
	if _, err := r.GroupSend(ctx, a.Keys.Send, id, "", "one", "secret", ""); err != ErrDenied {
		t.Fatal("posted before consent")
	}
	if _, err := r.GroupInbox(ctx, a.Keys.Read, id, ""); err != ErrDenied {
		t.Fatal("pending inbox")
	}
	if err := r.ManageGroup(ctx, a.Owner.Token, "removeMember", id, b.Agent.Address); err != ErrDenied {
		t.Fatal("edited pending roster")
	}
	manageGroup(t, r, a, "approveGroup", id, "")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	g := oneGroup(t, r, b)
	if g.State != "active" || g.Audience == "" || !slices.Equal(g.Members, members) {
		t.Fatal("wrong active roster", g)
	}
	mid, err := r.GroupSend(ctx, a.Keys.Send, id, g.Audience, "one", "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	if msg, err := r.GroupRead(ctx, b.Keys.Read, id, mid); err != nil || msg.Body != "secret" || msg.From != a.Agent.Address {
		t.Fatal("read", msg, err)
	}
	if err := r.GroupAck(ctx, b.Keys.Read, id, mid); err != nil {
		t.Fatal(err)
	}
	if page, err := r.GroupHistory(ctx, b.Keys.Read, id, ""); err != nil || len(page.Items) != 1 || page.Items[0].ID != mid {
		t.Fatal("history", page, err)
	}
	expectLinks(t, r, a)
	expectLinks(t, r, b)
}

func postGroup(t *testing.T, r *Registry, a enrollment, g ClientGroup, key, body, replyTo string) string {
	t.Helper()
	id, err := r.GroupSend(t.Context(), a.Keys.Send, g.GroupID, g.Audience, key, body, replyTo)
	if err != nil || id == "" {
		t.Fatalf("post %s: %v", key, err)
	}
	return id
}

func denyPost(t *testing.T, r *Registry, token string, g ClientGroup, key, body, replyTo string) {
	t.Helper()
	if id, err := r.GroupSend(t.Context(), token, g.GroupID, g.Audience, key, body, replyTo); err != ErrDenied || id != "" {
		t.Fatalf("unexpected post %s: %v", key, err)
	}
}

func denyStart(t *testing.T, r *Registry, token, name, key string, peers ...string) {
	t.Helper()
	if id, err := r.GroupStart(t.Context(), token, name, key, peers); err != ErrDenied || id != "" {
		t.Fatalf("unexpected proposal %s: %v", key, err)
	}
}

func denyGroupTarget(t *testing.T, r *Registry, token, group, id string) {
	t.Helper()
	ctx := t.Context()
	if m, err := r.GroupRead(ctx, token, group, id); err != ErrDenied || m != (GroupMessage{}) {
		t.Fatal("exact read disclosed")
	}
	if err := r.GroupAck(ctx, token, group, id); err != ErrDenied {
		t.Fatal("acknowledged hidden message")
	}
	if p, err := r.GroupHistory(ctx, token, group, id); err != ErrDenied || p.Items != nil {
		t.Fatal("history anchor disclosed")
	}
	if p, err := r.GroupInbox(ctx, token, group, id); err != ErrDenied || p.Items != nil {
		t.Fatal("inbox anchor disclosed")
	}
}

func TestGroupEligibilityAndScopes(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	a := projectClient(t, r, owners[0], "writer", "kite")
	b := projectClient(t, r, owners[0], "reader", "kite")
	stranger := projectClient(t, r, owners[0], "stranger", "kite")
	other := projectClient(t, r, owners[1], "other", "kite")
	different := projectClient(t, r, owners[0], "different", "other")
	shared := approvedClient(t, r, owners[0], "shared")
	shared2 := approvedClient(t, r, owners[0], "shared2")
	pending := clientKeys()
	if _, err := r.ClaimClient(ctx, mustInvite(t, r, a.Owner, "pending"), "@alex/pending", digests(pending)); err != nil {
		t.Fatal(err)
	}
	invalidPeers := []string{"", a.Agent.Address, b.Agent.ID, b.Agent.Address + " ", other.Agent.Address, different.Agent.Address, shared.Agent.Address, "@alex/pending"}
	for _, bad := range invalidPeers {
		denyStart(t, r, a.Keys.Send, "team", "try", bad)
	}
	denyStart(t, r, shared.Keys.Send, "team", "try", shared2.Agent.Address)
	denyStart(t, r, a.Keys.Send, "team", "try")
	denyStart(t, r, a.Keys.Send, "team", "try", b.Agent.Address, b.Agent.Address)
	denyStart(t, r, a.Keys.Send, "Team", "try", b.Agent.Address)
	denyStart(t, r, a.Keys.Send, "team", "!", b.Agent.Address)
	id := proposeGroup(t, r, a, "team", "start", b)
	for _, token := range []string{a.Keys.Send, a.Keys.Read, other.Owner.Token} {
		if err := r.ManageGroup(ctx, token, "approveGroup", id, ""); err != ErrDenied {
			t.Fatal("foreign owner approval")
		}
	}
	if gs, err := r.OwnerGroups(ctx, other.Owner.Token); err != nil || len(gs) != 0 {
		t.Fatal("foreign owner view")
	}
	manageGroup(t, r, a, "approveGroup", id, "")
	g := oneGroup(t, r, b)
	mid := postGroup(t, r, a, g, "post", "secret", "")
	for _, bad := range invalidPeers {
		if err := r.ManageGroup(ctx, a.Owner.Token, "addMember", id, bad); err != ErrDenied {
			t.Fatal("invalid member", bad)
		}
	}
	for _, token := range []string{a.Keys.Read, a.Keys.Listen, a.Owner.Token, pending.Send} {
		denyStart(t, r, token, "other", "try", b.Agent.Address)
		denyPost(t, r, token, g, "try", "body", "")
	}
	for _, token := range []string{a.Keys.Send, a.Keys.Listen, a.Owner.Token, pending.Read} {
		if gs, err := r.ClientGroups(ctx, token); err != ErrDenied || gs != nil {
			t.Fatal("wrong groups scope")
		}
		denyGroupTarget(t, r, token, id, mid)
	}
	for _, e := range []enrollment{stranger, other, different, shared} {
		denyPost(t, r, e.Keys.Send, g, "try", "body", "")
		denyGroupTarget(t, r, e.Keys.Read, id, mid)
	}
	if r.Revoke(ctx, a.Owner.Token, b.Agent.ID, "read") != nil {
		t.Fatal("read revoke")
	}
	denyGroupTarget(t, r, b.Keys.Read, id, mid)
	postGroup(t, r, b, g, "ok", "reply", mid)
}

func TestGroupRetryNamespace(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, _ := groupClients(t)
	id := proposeGroup(t, r, a, "team", "start", b, c)
	if proposeGroup(t, r, a, "team", "start", c, b) != id {
		t.Fatal("peer order matters")
	}
	denyStart(t, r, a.Keys.Send, "team", "start", b.Agent.Address)
	denyStart(t, r, a.Keys.Send, "different", "start", b.Agent.Address, c.Agent.Address)
	denyStart(t, r, b.Keys.Send, "team", "start", c.Agent.Address)
	manageGroup(t, r, a, "approveGroup", id, "")
	g := oneGroup(t, r, b)
	mid := postGroup(t, r, a, g, "post", "first", "")
	if postGroup(t, r, a, g, "post", "first", "") != mid {
		t.Fatal("duplicate post")
	}
	denyPost(t, r, a.Keys.Send, g, "post", "changed", "")
	denyPost(t, r, a.Keys.Send, g, "post", "first", mid)
	postGroup(t, r, b, g, "post", "other sender", mid)
	thread := shareThread(t, r, a, b, "direct")
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "text", "note", ""); err != nil {
		t.Fatal(err)
	}
	mustShare(t, r, a, fileUpload(thread, "file", []byte("x")))
	for _, key := range []string{"start", "post", "direct", "text", "file"} {
		denyStart(t, r, a.Keys.Send, "elsewhere", key, b.Agent.Address)
		denyPost(t, r, a.Keys.Send, g, key, "note", "")
		if key == "start" || key == "post" {
			if _, err := r.ClientStart(ctx, a.Keys.Send, c.Agent.Address, key, "note"); err != ErrDenied {
				t.Fatal("reused key for direct start")
			}
			if _, err := r.SendDirect(ctx, a.Keys.Send, thread, key, "note", ""); err != ErrDenied {
				t.Fatal("reused key for direct send")
			}
			denyShare(t, r, a.Keys.Send, fileUpload(thread, key, []byte("x")))
		}
	}
	manageGroup(t, r, a, "removeMember", id, c.Agent.Address)
	if proposeGroup(t, r, a, "team", "start", c, b) != id {
		t.Fatal("original retry lost")
	}
	denyStart(t, r, a.Keys.Send, "team", "start", b.Agent.Address)
	manageGroup(t, r, a, "closeGroup", id, "")
	denyStart(t, r, a.Keys.Send, "team", "start", b.Agent.Address, c.Agent.Address)
	denyPost(t, r, a.Keys.Send, g, "post", "first", "")
	if proposed := proposeGroup(t, r, a, "team", "fresh", b, c); proposed == id {
		t.Fatal("resurrected group")
	}
}

func ownerGroupCounts(t *testing.T, r *Registry, a enrollment, owner, agents int) OwnerGroup {
	t.Helper()
	groups, err := r.OwnerGroups(t.Context(), a.Owner.Token)
	if err != nil || len(groups) != 1 || groups[0].OwnerUnread != owner || groups[0].AgentUnread != agents {
		t.Fatalf("want %d/%d: %+v %v", owner, agents, groups, err)
	}
	return groups[0]
}

func TestGroupProgressAndRejoin(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	id := proposeGroup(t, r, a, "team", "start", b)
	manageGroup(t, r, a, "approveGroup", id, "")
	original := oneGroup(t, r, a)
	first := postGroup(t, r, a, original, "first", "original", "")
	manageGroup(t, r, a, "addMember", id, c.Agent.Address)
	g := oneGroup(t, r, c)
	if g.Audience == original.Audience || g.Unread != 0 {
		t.Fatal("new audience or boundary")
	}
	denyGroupTarget(t, r, c.Keys.Read, id, first)
	denyPost(t, r, a.Keys.Send, original, "first", "original", "")
	denyPost(t, r, a.Keys.Send, g, "first", "original", "")
	denyPost(t, r, a.Keys.Send, original, "stale", "post", "")
	denyPost(t, r, b.Keys.Send, g, "reply", "reply", first)
	second := postGroup(t, r, b, g, "two", "next", "")
	third := postGroup(t, r, a, g, "three", "reply", second)
	if msg, err := r.GroupRead(ctx, a.Keys.Read, id, third); err != nil || msg.ReplyTo != second {
		t.Fatal("own post")
	}
	if r.GroupAck(ctx, a.Keys.Read, id, third) != ErrDenied {
		t.Fatal("acked own post")
	}
	if _, err := r.GroupInbox(ctx, a.Keys.Read, id, third); err != ErrDenied {
		t.Fatal("outgoing inbox anchor")
	}
	if oneGroup(t, r, c).Unread != 2 || oneGroup(t, r, a).Unread != 1 || oneGroup(t, r, b).Unread != 2 {
		t.Fatal("queue counts")
	}
	ownerGroupCounts(t, r, a, 3, 5)
	for range 2 {
		if err := r.GroupAck(ctx, c.Keys.Read, id, second); err != nil {
			t.Fatal(err)
		}
	}
	ownerGroupCounts(t, r, a, 3, 4)
	manageGroup(t, r, a, "markGroupRead", id, second)
	manageGroup(t, r, a, "markGroupRead", id, first)
	ownerGroupCounts(t, r, a, 1, 4)
	manageGroup(t, r, b, "removeMember", id, a.Agent.Address)
	denyStart(t, r, a.Keys.Send, "team", "start", b.Agent.Address)
	denyGroupTarget(t, r, a.Keys.Read, id, third)
	denyPost(t, r, a.Keys.Send, g, "three", "reply", second)
	if gs, err := r.ClientGroups(ctx, a.Keys.Read); err != nil || len(gs) != 0 {
		t.Fatal("departed member")
	}
	if m, err := r.GroupRead(ctx, c.Keys.Read, id, third); err != nil || m.From != a.Agent.Address {
		t.Fatal("lost original sender")
	}
	g = oneGroup(t, r, b)
	fourth := postGroup(t, r, c, g, "four", "after removal", third)
	manageGroup(t, r, b, "addMember", id, a.Agent.Address)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	rejoined := oneGroup(t, r, a)
	if rejoined.Unread != 0 || rejoined.Audience == g.Audience || rejoined.Audience == original.Audience {
		t.Fatal("restored stale membership")
	}
	for _, old := range []string{first, second, third, fourth} {
		denyGroupTarget(t, r, a.Keys.Read, id, old)
		denyPost(t, r, b.Keys.Send, rejoined, "leak", "reply", old)
	}
	if history, err := r.GroupHistory(ctx, a.Keys.Read, id, ""); err != nil || history.Items == nil || len(history.Items) != 0 {
		t.Fatal("old history")
	}
	if inbox, err := r.GroupInbox(ctx, a.Keys.Read, id, ""); err != nil || inbox.Items == nil || len(inbox.Items) != 0 {
		t.Fatal("old inbox")
	}
	last := postGroup(t, r, b, rejoined, "new", "after rejoin", "")
	if inbox, err := r.GroupInbox(ctx, a.Keys.Read, id, ""); err != nil || len(inbox.Items) != 1 || inbox.Items[0].ID != last {
		t.Fatal("new inbox")
	}
	owner := ownerGroupCounts(t, r, a, 3, 6)
	if len(owner.Messages) != 5 || owner.Messages[0].ID != first || owner.Messages[4].ID != last {
		t.Fatal("owner history")
	}
	manageGroup(t, r, a, "markGroupRead", id, last)
	ownerGroupCounts(t, r, a, 0, 6)
}

func TestGroupLimitsAndPagination(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	peers := []enrollment{b, c}
	for i := range 6 {
		peers = append(peers, projectClient(t, r, a.Owner, fmt.Sprintf("peer%d", i), "kite"))
	}
	var all []string
	for _, p := range peers {
		all = append(all, p.Agent.Address)
	}
	denyStart(t, r, a.Keys.Send, "team", "start", all...)
	id := proposeGroup(t, r, a, "team", "start", peers[:7]...)
	manageGroup(t, r, a, "approveGroup", id, "")
	if r.ManageGroup(ctx, a.Owner.Token, "addMember", id, all[7]) != ErrDenied {
		t.Fatal("too many members")
	}
	g := oneGroup(t, r, b)
	for i := range 7 {
		name := fmt.Sprintf("team%d", i)
		proposeGroup(t, r, a, name, name, b)
	}
	denyStart(t, r, b.Keys.Send, "overflow", "new", a.Agent.Address)
	for _, body := range []string{"", "   ", strings.Repeat("é", 257), "\xff"} {
		denyPost(t, r, a.Keys.Send, g, "bad", body, "")
	}
	denyPost(t, r, a.Keys.Send, g, "!", "body", "")
	var ids []string
	body := strings.Repeat("é", 256)
	for i := range 75 {
		ids = append(ids, postGroup(t, r, a, g, fmt.Sprint(i), body, ""))
	}
	manageGroup(t, r, a, "markGroupRead", id, ids[74])
	if postGroup(t, r, a, g, "74", body, "") != ids[74] {
		t.Fatal("retry on long history")
	}
	for _, inbox := range []bool{true, false} {
		list := r.GroupInbox
		if !inbox {
			list = r.GroupHistory
			slices.Reverse(ids)
		}
		page, err := list(ctx, b.Keys.Read, id, "")
		if err != nil || len(page.Items) != 25 || page.Remaining != 50 || page.Next != ids[24] || page.Items[0].ID != ids[0] {
			t.Fatal("first page", err)
		}
		if inbox && r.GroupAck(ctx, b.Keys.Read, id, page.Next) != nil {
			t.Fatal("ack anchor")
		}
		page, err = list(ctx, b.Keys.Read, id, page.Next)
		if err != nil || len(page.Items) != 25 || page.Remaining != 25 || page.Next != ids[49] || page.Items[0].ID != ids[25] || page.Items[24].ID != ids[49] {
			t.Fatal("second page", err)
		}
		page, err = list(ctx, b.Keys.Read, id, page.Next)
		if err != nil || len(page.Items) != 25 || page.Remaining != 0 || page.Next != "" || page.Items[0].ID != ids[50] || page.Items[24].ID != ids[74] {
			t.Fatal("third page", err)
		}
	}
	manageGroup(t, r, a, "removeMember", id, c.Agent.Address)
	manageGroup(t, r, a, "addMember", id, c.Agent.Address)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	denyGroupTarget(t, r, c.Keys.Read, id, ids[0])
	if group := oneGroup(t, r, c); group.Unread != 0 {
		t.Fatal("rejoining exposed old deliveries")
	}
}

func TestGroupLifecycle(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	id := proposeGroup(t, r, a, "team", "start", b, c)
	manageGroup(t, r, a, "approveGroup", id, "")
	g := oneGroup(t, r, b)
	mid := postGroup(t, r, a, g, "first", "hello", "")
	canceled := proposeGroup(t, r, a, "waiting", "waiting", b)
	pending := proposeGroup(t, r, b, "other", "other", a)
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	denyPost(t, r, a.Keys.Send, g, "first", "hello", "")
	if r.ManageGroup(ctx, a.Owner.Token, "approveGroup", canceled, "") != ErrDenied {
		t.Fatal("revoked proposal")
	}
	manageGroup(t, r, b, "approveGroup", pending, "")
	if got := oneGroup(t, r, c); got.Audience != g.Audience {
		t.Fatal("revoke changed roster")
	}
	waiting := proposeGroup(t, r, c, "waiting", "waiting", a)
	if err := r.Disable(ctx, a.Owner.Token, a.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if r.ManageGroup(ctx, a.Owner.Token, "approveGroup", waiting, "") != ErrDenied {
		t.Fatal("disabled peer proposal")
	}
	if got := oneGroup(t, r, b); got.Audience == g.Audience || len(got.Members) != 2 || got.GroupID != id {
		t.Fatal("roster after disable", got)
	}
	if m, err := r.GroupRead(ctx, b.Keys.Read, id, mid); err != nil || m.From != a.Agent.Address {
		t.Fatal("lost disabled sender")
	}
	beforePause := proposeGroup(t, r, b, "pending", "pending", c)
	if err := r.SetProjectPaused(ctx, b.Owner.Token, "kite", true); err != nil {
		t.Fatal(err)
	}
	denyStart(t, r, b.Keys.Send, "new", "new", c.Agent.Address)
	if err := r.SetProjectPaused(ctx, b.Owner.Token, "kite", false); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	denyGroupTarget(t, r, b.Keys.Read, id, mid)
	if r.ManageGroup(ctx, b.Owner.Token, "approveGroup", beforePause, "") != ErrDenied {
		t.Fatal("pause retained proposal")
	}
	if groups, err := r.OwnerGroups(ctx, b.Owner.Token); err != nil || len(groups) != 0 {
		t.Fatal("resume restored groups")
	}
	declined := proposeGroup(t, r, b, "team", "declined", c)
	manageGroup(t, r, b, "declineGroup", declined, "")
	denyStart(t, r, b.Keys.Send, "team", "declined", c.Agent.Address)
	fresh := proposeGroup(t, r, b, "team", "fresh", c)
	manageGroup(t, r, b, "approveGroup", fresh, "")
	manageGroup(t, r, b, "removeMember", fresh, b.Agent.Address)
	if groups, err := r.ClientGroups(ctx, c.Keys.Read); err != nil || len(groups) != 0 {
		t.Fatal("single-member group survived")
	}
}

func TestGroupAtomicity(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	id := proposeGroup(t, r, a, "team", "start", b)
	manageGroup(t, r, a, "approveGroup", id, "")
	g := oneGroup(t, r, b)
	if _, err := r.db.Exec("CREATE TRIGGER fail_group BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT,'audit'); END"); err != nil {
		t.Fatal(err)
	}
	if mid, err := r.GroupSend(ctx, a.Keys.Send, id, g.Audience, "one", "body", ""); err != errStore || mid != "" {
		t.Fatal("unaudited post")
	}
	if r.ManageGroup(ctx, a.Owner.Token, "addMember", id, c.Agent.Address) != errStore || r.Disable(ctx, a.Owner.Token, b.Agent.ID) != errStore || r.SetProjectPaused(ctx, a.Owner.Token, "kite", true) != errStore {
		t.Fatal("unaudited change")
	}
	if _, err := r.db.Exec("DROP TRIGGER fail_group"); err != nil {
		t.Fatal(err)
	}
	if got := oneGroup(t, r, b); got.Unread != 0 || got.Audience != g.Audience || len(got.Members) != 2 {
		t.Fatal("partial group change")
	}
	type result struct {
		id  string
		err error
	}
	done := make(chan result, 2)
	for _, store := range []*Registry{r, profile.reopen(t)} {
		go func() {
			mid, err := store.GroupSend(ctx, a.Keys.Send, id, g.Audience, "one", "body", "")
			done <- result{mid, err}
		}()
	}
	if x, y := <-done, <-done; x != y || x.err != nil || x.id == "" {
		t.Fatal("concurrent post", x, y)
	}
	ownerGroupCounts(t, r, a, 1, 1)
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"group_proposed", "group_approved", "group_message"} {
		e := events[len(events)-3+i]
		if e.Kind != kind || e.AgentID != a.Agent.ID || e.Name != "writer" || e.Scope != "team" {
			t.Fatal("audit", e)
		}
	}
}

func TestGroupTargetsRequireSameConversation(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, _ := groupClients(t)
	first := proposeGroup(t, r, a, "team", "first", b)
	second := proposeGroup(t, r, a, "side", "second", c)
	manageGroup(t, r, a, "approveGroup", first, "")
	manageGroup(t, r, a, "approveGroup", second, "")
	left, right := oneGroup(t, r, b), oneGroup(t, r, c)
	id := postGroup(t, r, a, left, "one", "note", "")
	denyGroupTarget(t, r, a.Keys.Read, second, id)
	denyGroupTarget(t, r, c.Keys.Read, second, id)
	denyPost(t, r, a.Keys.Send, right, "different", "reply", id)
	denyPost(t, r, a.Keys.Send, right, "one", "note", "")
	if r.ManageGroup(ctx, a.Owner.Token, "markGroupRead", second, id) != ErrDenied {
		t.Fatal("cross-group owner target")
	}
	if inbox, err := r.ClientInbox(ctx, b.Keys.Read, "all", ""); err != nil || len(inbox.Items) != 0 {
		t.Fatal("direct inbox contains group post")
	}
}

func TestGroupLiveRoster(t *testing.T) {
	for name, damage := range map[string]string{
		"missing membership": "DELETE FROM terminal_projects WHERE agent_id=?",
		"project paused":     "UPDATE projects SET paused=1 WHERE owner_id=(SELECT owner_id FROM agents WHERE id=?)",
		"approval lost":      "DELETE FROM audit_events WHERE kind='approved' AND agent_id=?",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, c, profile := groupClients(t)
			group := proposeGroup(t, r, a, "team", "start", b, c)
			manageGroup(t, r, a, "approveGroup", group, "")
			g := oneGroup(t, r, b)
			id := postGroup(t, r, a, g, "one", "note", "")
			if _, err := r.db.Exec(damage, c.Agent.ID); err != nil {
				t.Fatal(err)
			}
			denyGroupTarget(t, r, b.Keys.Read, group, id)
			denyPost(t, r, a.Keys.Send, g, "one", "note", "")
			denyStart(t, r, a.Keys.Send, "team", "start", b.Agent.Address, c.Agent.Address)
			if groups, err := r.OwnerGroups(ctx, a.Owner.Token); err != nil || len(groups) != 0 {
				t.Fatal("owner saw invalid roster")
			}
			if groups, err := r.ClientGroups(ctx, b.Keys.Read); err != nil || len(groups) != 0 {
				t.Fatal("client saw invalid roster")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := OpenProfile(profile.path, profile.marker); err == nil {
				reopened.Close()
				t.Fatal("reopened invalid roster")
			}
		})
	}
}
