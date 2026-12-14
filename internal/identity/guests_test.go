package identity

import (
	"sync"
	"testing"
	"time"

	"agent-messenger/internal/clientapi"
)

func TestGuestPass(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := museClients(t)
	other := approvedClient(t, r, a.Owner, "other")
	work := projectClient(t, r, a.Owner, "office", "work")
	for _, target := range []string{b.Agent.ID, work.Agent.ID, ""} {
		if _, err := r.IssueGuest(ctx, a.Owner.Token, target); err != ErrDenied {
			t.Fatal("ineligible host", err)
		}
	}
	if _, err := r.Invite(ctx, a.Owner.Token, "guest-private"); err != ErrDenied {
		t.Fatal("spoofed guest")
	}
	pass, err := r.IssueGuest(ctx, a.Owner.Token, a.Agent.ID)
	if err != nil || pass.State != "issued" || !clientapi.ValidToken(pass.Secret) {
		t.Fatal("issue", err)
	}
	if _, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, false); err != ErrDenied {
		t.Fatal("consent bypass")
	}
	if _, err := r.JoinGuest(ctx, pass.Secret, b.Agent.Address, true); err != ErrDenied {
		t.Fatal("wrong pairing")
	}
	g, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true)
	if err != nil || g.State != "active" || g.ID != pass.ID || g.Host != a.Agent.Address || g.Address != pass.Address ||
		!g.Expires.IsZero() || !clientapi.ValidToken(g.Secret) || g.Secret == pass.Secret {
		t.Fatal("join", err)
	}
	if _, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true); err != ErrDenied {
		t.Fatal("replay")
	}
	if _, err := r.GuestStatus(ctx, pass.Secret); err != ErrDenied {
		t.Fatal("invite doubled as a room key")
	}
	if err := r.RevokeGuest(ctx, b.Owner.Token, g.ID); err != ErrDenied {
		t.Fatal("another owner revoked the guest")
	}
	if got, err := r.Guests(ctx, b.Owner.Token); err != nil || len(got) != 0 {
		t.Fatal("foreign pass leak")
	}
	got, err := r.Guests(ctx, a.Owner.Token)
	if err != nil || len(got) != 1 || got[0].ID != g.ID || got[0].State != "active" || got[0].Secret != "" || !got[0].Expires.IsZero() {
		t.Fatal("owner list", err)
	}
	info, err := r.GuestStatus(ctx, g.Secret)
	if err != nil || info != got[0] {
		t.Fatal("activation", err)
	}
	links, err := r.ClientThreads(ctx, a.Keys.Read)
	if err != nil || len(links) != 1 || links[0].Peer != info.Address {
		t.Fatal("missing room", err)
	}
	thread := links[0].ThreadID
	if _, err := r.ClientStart(ctx, other.Keys.Send, info.Address, "no", "no"); err != ErrDenied {
		t.Fatal("other agent start")
	}
	if _, err := r.ClientStart(ctx, b.Keys.Send, info.Address, "no", "no"); err != ErrDenied {
		t.Fatal("other owner start")
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != ErrDenied {
		t.Fatal("guest delegation")
	}
	for _, scope := range []string{"read", "send", "listen"} {
		if _, err := r.Authenticate(ctx, g.Secret, scope); err != ErrDenied {
			t.Fatal("guest as client")
		}
		if _, err := r.Rotate(ctx, a.Owner.Token, info.AgentID, scope); err != ErrDenied {
			t.Fatal("guest key minted")
		}
	}
	if _, err := r.IssueGuest(ctx, a.Owner.Token, info.AgentID); err != ErrDenied {
		t.Fatal("guest hosting guests")
	}
	id, err := r.GuestSend(ctx, g.Secret, "a", "hello", "")
	if err != nil || id == "" {
		t.Fatal("delivery", err)
	}
	if again, err := r.GuestSend(ctx, g.Secret, "a", "hello", ""); err != nil || again != id {
		t.Fatal("retry", err)
	}
	if _, err := r.GuestSend(ctx, g.Secret, "a", "changed", ""); err != ErrDenied {
		t.Fatal("key reuse")
	}
	if m, err := r.ClientRead(ctx, a.Keys.Read, thread, id); err != nil || m.Body != "hello" || m.Origin != "trusted" {
		t.Fatal("host read", err)
	}
	answer, err := r.SendDirect(ctx, a.Keys.Send, thread, "answer", "welcome", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.GuestAck(ctx, g.Secret, id); err != ErrDenied {
		t.Fatal("ack outbound")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	list, err := r.GuestInbox(ctx, g.Secret)
	if err != nil || len(list) != 1 || list[0].ID != answer || list[0].ReplyTo != id || list[0].Body != "welcome" {
		t.Fatal("inbox after restart", err)
	}
	if err := r.GuestAck(ctx, g.Secret, answer); err != nil {
		t.Fatal(err)
	}
	if list, err := r.GuestInbox(ctx, g.Secret); err != nil || len(list) != 0 {
		t.Fatal("ack", err)
	}
	ticket, err := r.GuestTransfer(ctx, g.Secret, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.GuestTransfer(ctx, g.Secret, true); err != ErrDenied {
		t.Fatal("outstanding ticket replaced")
	}
	for _, key := range []string{g.Secret, ticket, a.Keys.Read} {
		if _, err := r.RedeemGuest(ctx, ticket, a.Agent.Address, true, digests(Keys{Read: key}).Read); err != ErrDenied {
			t.Fatal("reused digest", err)
		}
	}
	key := newToken()
	next, err := r.RedeemGuest(ctx, ticket, a.Agent.Address, true, digests(Keys{Read: key}).Read)
	if err != nil || next.ID != g.ID || next.Address != info.Address || next.Secret != "" {
		t.Fatal("lost identity", err)
	}
	if _, err := r.RedeemGuest(ctx, ticket, a.Agent.Address, true, digests(clientKeys()).Send); err != ErrDenied {
		t.Fatal("replay transfer")
	}
	if info, err := r.GuestStatus(ctx, key); err != nil || info.ID != g.ID {
		t.Fatal("lost handoff response stranded pairing")
	}
	if err := r.LeaveGuest(ctx, g.Secret); err != ErrDenied {
		t.Fatal("old credential")
	}
	if _, err := r.GuestSend(ctx, key, "b", "thanks", answer); err != nil {
		t.Fatal("lost pairing", err)
	}
	if err := r.LeaveGuest(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GuestStatus(ctx, key); err != ErrDenied {
		t.Fatal("still connected")
	}
	if _, err := r.ClientRead(ctx, a.Keys.Read, thread, id); err != ErrDenied {
		t.Fatal("stale room")
	}
	if _, err := r.ClientStart(ctx, a.Keys.Send, info.Address, "again", "no"); err != ErrDenied {
		t.Fatal("trapped")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	profile.reopen(t)
}

func TestGuestInviteCancellation(t *testing.T) {
	for _, action := range []string{"revoke", "disable", "pause", "remove read", "remove send"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			r, host, _, _ := museClients(t)
			p, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "revoke":
				err = r.RevokeGuest(ctx, host.Owner.Token, p.ID)
			case "disable":
				err = r.Disable(ctx, host.Owner.Token, host.Agent.ID)
			case "pause":
				if err := r.SetProjectPaused(ctx, host.Owner.Token, "household", true); err != nil {
					t.Fatal(err)
				}
				err = r.SetProjectPaused(ctx, host.Owner.Token, "household", false)
			case "remove read":
				err = r.Revoke(ctx, host.Owner.Token, host.Agent.ID, "read")
			case "remove send":
				err = r.Revoke(ctx, host.Owner.Token, host.Agent.ID, "send")
			}
			if err != nil {
				t.Fatal(err)
			}
			if g, err := r.JoinGuest(ctx, p.Secret, p.Host, true); err != ErrDenied || g != (GuestPass{}) {
				t.Fatal("ineligible join", err)
			}
		})
	}
}

func TestGuestRevocation(t *testing.T) {
	for _, stage := range []string{"revoke", "disconnect", "disable", "pause", "left", "transfer-expired"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			r, a, _, profile := museClients(t)
			g, thread := joinedGuest(t, r, a)
			lease := listenGuest(t, r, g.Secret, true)
			ticket, err := r.GuestTransfer(ctx, g.Secret, true)
			if err != nil {
				t.Fatal(err)
			}
			switch stage {
			case "revoke":
				err = r.RevokeGuest(ctx, a.Owner.Token, g.ID)
			case "left":
				err = r.LeaveGuest(ctx, g.Secret)
			case "transfer-expired":
				now := r.now().Add(5 * time.Minute)
				r.now = func() time.Time { return now }
			case "disconnect":
				err = r.DecidePair(ctx, a.Owner.Token, thread, "disconnect")
			case "disable":
				err = r.Disable(ctx, a.Owner.Token, a.Agent.ID)
			case "pause":
				err = r.SetProjectPaused(ctx, a.Owner.Token, "household", true)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.RedeemGuest(ctx, ticket, a.Agent.Address, true, digests(clientKeys()).Send); err != ErrDenied {
				t.Fatal("redeemed dead transfer", err)
			}
			if stage != "transfer-expired" {
				denyGuestDelivery(t, r, g.Secret, lease.PublicKey)
				checkGuestStates(t, r, nil)
				if _, err := r.GuestInbox(ctx, g.Secret); err != ErrDenied {
					t.Fatal("still live", err)
				}
				if err := r.RevokeGuest(ctx, a.Owner.Token, g.ID); err != ErrDenied {
					t.Fatal("revoked a closed pass", err)
				}
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			profile.reopen(t)
		})
	}
}

func TestGuestConcurrentJoin(t *testing.T) {
	r, a, _, profile := museClients(t)
	other := profile.reopen(t)
	other.now = r.now
	stores := []*Registry{r, other}
	ctx := t.Context()
	p, err := r.IssueGuest(ctx, a.Owner.Token, a.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	type result struct {
		pass GuestPass
		err  error
	}
	start := make(chan struct{})
	results := make(chan result, 8)
	for i := range cap(results) {
		wg.Go(func() {
			<-start
			pass, err := stores[i%len(stores)].JoinGuest(ctx, p.Secret, a.Agent.Address, true)
			results <- result{pass, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	n := 0
	for result := range results {
		if result.err == nil {
			if result.pass.State != "active" || !clientapi.ValidToken(result.pass.Secret) {
				t.Fatal("winner did not receive an active room key")
			}
			n++
		} else if result.err != ErrDenied || result.pass != (GuestPass{}) {
			t.Fatal("loser received a pass or unexpected error", result.err)
		}
	}
	if n != 1 {
		t.Fatal("joins", n)
	}
	inbox, err := r.ClientInbox(ctx, a.Keys.Read, "all", "")
	if err != nil || len(inbox.Items) != 1 || inbox.Items[0].From != p.Address || inbox.Items[0].Kind != "request" {
		t.Fatal("expected one introduction from the guest", err)
	}
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, event := range events {
		if event.AgentID == p.AgentID {
			if "@"+a.Owner.Handle+"/"+event.Name != p.Address {
				t.Fatal("unexpected guest in audit")
			}
			kinds = append(kinds, event.Kind)
		}
	}
	if len(kinds) != 2 || kinds[0] != "guest_invited" || kinds[1] != "guest_joined" {
		t.Fatal("unexpected guest events", kinds)
	}
}

func TestGuestLimits(t *testing.T) {
	ctx := t.Context()
	r, a, _, profile := museClients(t)
	pass, err := r.IssueGuest(ctx, a.Owner.Token, a.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, a, "agent", a.Agent.ID, true)
	if g, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true); err != ErrDenied || g != (GuestPass{}) {
		t.Fatal("stopped greeting", err)
	}
	stopDelivery(t, r, a, "agent", a.Agent.ID, false)
	g, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true)
	if err != nil {
		t.Fatal("stopped join consumed invite", err)
	}
	links, err := r.ClientThreads(ctx, a.Keys.Read)
	if err != nil || len(links) != 1 {
		t.Fatal("links", err)
	}
	thread := links[0].ThreadID
	denyShare(t, r, a.Keys.Send, fileUpload(thread, "upload", []byte("hi")))
	if _, err := r.SendTypedDirect(ctx, a.Keys.Send, thread, "k", "text", "", "proposal"); err != ErrDenied {
		t.Fatal("non-text guest scope", err)
	}
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "question", false); err != ErrDenied {
		t.Fatal("invalid guest type")
	}
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "message", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GuestSend(ctx, g.Secret, "k", "hello", ""); err != ErrDenied {
		t.Fatal("guest bypassed policy", err)
	}
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "message", true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GuestSend(ctx, g.Secret, "k", "hello", ""); err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, a, "thread", thread, true)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if _, err := r.GuestSend(ctx, g.Secret, "k", "hello", ""); err != ErrDenied {
		t.Fatal("guest retry bypassed stop")
	}
	if _, err := r.GuestSend(ctx, g.Secret, "new", "hello", ""); err != ErrDenied {
		t.Fatal("guest bypassed stop")
	}
	if err := r.LeaveGuest(ctx, g.Secret); err != nil {
		t.Fatal("stop trapped guest", err)
	}
}

func TestGuestInviteExpiry(t *testing.T) {
	ctx := t.Context()
	r, host, _, profile := museClients(t)
	now := r.now()
	r.now = func() time.Time { return now }
	first, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	deadline := now.Add(24 * time.Hour)
	if err != nil || !first.Expires.Equal(deadline) {
		t.Fatal("expected 24-hour invite", first.Expires, err)
	}
	second, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	r.now = func() time.Time { return now }
	now = deadline.Add(-time.Nanosecond)
	active, err := r.JoinGuest(ctx, first.Secret, first.Host, true)
	if err != nil {
		t.Fatal("invite expired early", err)
	}
	now = deadline
	if result, err := r.JoinGuest(ctx, second.Secret, second.Host, true); err != ErrDenied || result != (GuestPass{}) {
		t.Fatal("expired invite accepted", err)
	}
	passes, err := r.Guests(ctx, host.Owner.Token)
	if err != nil || len(passes) != 1 || passes[0].ID != first.ID || passes[0].State != "active" {
		t.Fatal("guest list after expiry", err)
	}
	if _, err := r.GuestSend(ctx, active.Secret, "a", "hello", ""); err != nil {
		t.Fatal("active room expired with invite", err)
	}
}

func TestGuestJoinRollback(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	p, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`CREATE TRIGGER fail_join BEFORE INSERT ON audit_events
		WHEN NEW.kind = 'guest_joined' BEGIN SELECT RAISE(ABORT, 'error'); END`); err != nil {
		t.Fatal(err)
	}
	if got, err := r.JoinGuest(ctx, p.Secret, p.Host, true); err != errStore || got != (GuestPass{}) {
		t.Fatal("failed join returned access", err)
	}
	if rooms, err := r.ClientThreads(ctx, host.Keys.Read); err != nil || len(rooms) != 0 {
		t.Fatal("failed join left a room", err)
	}
	if passes, err := r.Guests(ctx, host.Owner.Token); err != nil || len(passes) != 1 || passes[0].State != "issued" || passes[0].Secret != "" {
		t.Fatal("failed join changed the pass", err)
	}
	if _, err := r.db.Exec("DROP TRIGGER fail_join"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.JoinGuest(ctx, p.Secret, p.Host, true); err != nil || got.State != "active" {
		t.Fatal("failed join consumed invite", err)
	}
}

func TestGuestMembershipEvidence(t *testing.T) {
	for name, change := range map[string]string{
		"missing join":     "UPDATE audit_events SET kind='approved' WHERE kind='guest_joined'",
		"missing approval": "UPDATE audit_events SET kind='guest_joined' WHERE kind='approved'",
		"missing project":  "UPDATE audit_events SET scope='' WHERE kind='guest_joined'",
	} {
		t.Run(name, func(t *testing.T) {
			r, host, _, profile := museClients(t)
			joinedGuest(t, r, host)
			if _, err := r.db.Exec(change); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				t.Fatal("reopened with invalid membership evidence", err)
			}
		})
	}
}
