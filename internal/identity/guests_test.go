package identity

import (
	"agent-messenger/internal/clientapi"
	"sync"
	"testing"
	"time"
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
	if err != nil || !clientapi.ValidToken(pass.Secret) {
		t.Fatal("issue", err)
	}
	if _, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, false); err != ErrDenied {
		t.Fatal("consent bypass")
	}
	if _, err := r.JoinGuest(ctx, pass.Secret, b.Agent.Address, true); err != ErrDenied {
		t.Fatal("wrong pairing")
	}
	g, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true)
	if err != nil || g.State != "waiting" || g.ID != pass.ID || g.Code == "" || !clientapi.ValidToken(g.Secret) {
		t.Fatal("join", err)
	}
	if _, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true); err != ErrDenied {
		t.Fatal("replay")
	}
	if _, err := r.GuestSend(ctx, g.Secret, "a", "hello", ""); err != ErrDenied {
		t.Fatal("early send")
	}
	if _, err := r.GuestInbox(ctx, g.Secret); err != ErrDenied {
		t.Fatal("early read")
	}
	if err := r.ReviewGuest(ctx, b.Owner.Token, g.ID, true); err != ErrDenied {
		t.Fatal("wrong reviewer")
	}
	if got, err := r.Guests(ctx, b.Owner.Token); err != nil || len(got) != 0 {
		t.Fatal("foreign pass leak")
	}
	got, err := r.Guests(ctx, a.Owner.Token)
	if err != nil || len(got) != 1 || got[0].Code != g.Code || got[0].Secret != "" {
		t.Fatal("review", err)
	}
	if err := r.ReviewGuest(ctx, a.Owner.Token, g.ID, true); err != nil {
		t.Fatal(err)
	}
	info, err := r.GuestStatus(ctx, g.Secret)
	if err != nil || info.State != "active" || info.ID != g.ID || info.Secret != "" {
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

func TestGuestRevocation(t *testing.T) {
	for _, stage := range []string{"issued", "claimed", "approved", "expired", "claim-expired", "disconnect", "disable", "pause", "left", "transfer-expired"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			r, a, _, profile := museClients(t)
			p, err := r.IssueGuest(ctx, a.Owner.Token, a.Agent.ID)
			if err != nil {
				t.Fatal(err)
			}
			expire := func() { r.now = func() time.Time { return p.Expires.Add(time.Hour) } }
			revoke := func() {
				if err := r.ReviewGuest(ctx, a.Owner.Token, p.ID, false); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "issued" {
				revoke()
			}
			if stage == "expired" {
				expire()
			}
			g, err := r.JoinGuest(ctx, p.Secret, a.Agent.Address, true)
			if stage == "issued" || stage == "expired" {
				if err != ErrDenied {
					t.Fatal("claim survived")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if stage == "claimed" {
				revoke()
			}
			if stage == "left" {
				if err := r.LeaveGuest(ctx, g.Secret); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "claim-expired" {
				expire()
			}
			err = r.ReviewGuest(ctx, a.Owner.Token, p.ID, true)
			if stage == "claimed" || stage == "left" || stage == "claim-expired" {
				if err != ErrDenied {
					t.Fatal("approved dead claim")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			lease := listenGuest(t, r, g.Secret, true)
			ticket, err := r.GuestTransfer(ctx, g.Secret, true)
			if err != nil {
				t.Fatal(err)
			}
			switch stage {
			case "approved":
				revoke()
			case "transfer-expired":
				expire()
			case "disconnect":
				links, _ := r.ClientThreads(ctx, a.Keys.Read)
				err = r.DecidePair(ctx, a.Owner.Token, links[0].ThreadID, "disconnect")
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
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			profile.reopen(t)
		})
	}
}

func TestGuestConcurrentClaim(t *testing.T) {
	r, a, _, _ := museClients(t)
	ctx := t.Context()
	p, err := r.IssueGuest(ctx, a.Owner.Token, a.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Go(func() { _, err := r.JoinGuest(ctx, p.Secret, a.Agent.Address, true); results <- err })
	}
	wg.Wait()
	close(results)
	n := 0
	for err := range results {
		if err == nil {
			n++
		} else if err != ErrDenied {
			t.Fatal(err)
		}
	}
	if n != 1 {
		t.Fatal("claims", n)
	}
}

func TestGuestLimits(t *testing.T) {
	ctx := t.Context()
	r, a, _, profile := museClients(t)
	pass, err := r.IssueGuest(ctx, a.Owner.Token, a.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.JoinGuest(ctx, pass.Secret, a.Agent.Address, true)
	if err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, a, "agent", a.Agent.ID, true)
	if err := r.ReviewGuest(ctx, a.Owner.Token, pass.ID, true); err != ErrDenied {
		t.Fatal("stopped greeting", err)
	}
	stopDelivery(t, r, a, "agent", a.Agent.ID, false)
	if err := r.ReviewGuest(ctx, a.Owner.Token, pass.ID, true); err != nil {
		t.Fatal(err)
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
