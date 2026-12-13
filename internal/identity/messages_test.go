package identity

import (
	"fmt"
	"strings"
	"testing"
)

func TestDirectAccess(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := museClients(t)
	third := approvedClient(t, r, b.Owner, "scout")
	id := releaseLink(t, r, a, b, "start")
	if r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("accept")
	}
	first := checkView(t, r, a, b, id, "active", "", 1).Messages[0]
	for _, bad := range []string{a.Owner.Token, b.Keys.Listen, b.Keys.Send, third.Keys.Read} {
		if got, err := r.ClientRead(ctx, bad, id, first.ID); err != ErrDenied || got != (ClientMessage{}) {
			t.Fatal("read isolation failed")
		}
	}
	for _, bad := range []string{b.Owner.Token, b.Keys.Listen, b.Keys.Read, third.Keys.Send} {
		if got, err := r.SendDirect(ctx, bad, id, "start", "reply", first.ID); err != ErrDenied || got != "" {
			t.Fatal("send isolation failed")
		}
	}
	if _, err := r.ClientStart(ctx, a.Keys.Send, third.Agent.Address, "start", firstNote); err != ErrDenied {
		t.Fatal("request retry changed destination")
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, id, "start", firstNote, ""); err != ErrDenied {
		t.Fatal("send reused request key")
	}
	if _, err := r.SendDirect(ctx, b.Keys.Send, id, "start", "reply", "unknown"); err != ErrDenied {
		t.Fatal("unknown reply target")
	}
	reply, err := r.SendDirect(ctx, b.Keys.Send, id, "start", "reply", first.ID)
	if err != nil || reply == "" || reply == id || reply == first.ID {
		t.Fatal("linked reply failed")
	}
	send, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "send")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][3]string{{b.Keys.Send, "reply", first.ID}, {send, "edit", first.ID}, {send, "reply", ""}} {
		if got, err := r.SendDirect(ctx, bad[0], id, "start", bad[1], bad[2]); err != ErrDenied || got != "" {
			t.Fatal("invalid retry allowed")
		}
	}
	if got, err := r.SendDirect(ctx, send, id, "start", "reply", first.ID); err != nil || got != reply {
		t.Fatal("authorized retry failed")
	}
	last, err := r.SendDirect(ctx, a.Keys.Send, id, "next", "thanks", reply)
	if err != nil {
		t.Fatal(err)
	}
	view := checkView(t, r, b, a, id, "active", "", 3)
	got, err := r.ClientRead(ctx, a.Keys.Read, id, reply)
	want := ClientMessage{ThreadID: id, ID: reply, From: b.Agent.Address, Body: "reply", ReplyTo: first.ID, At: r.now(), Kind: "reply", Origin: "trusted"}
	if err != nil || got != want || view.Messages[1].ID != reply || view.Messages[1].SenderID != b.Agent.ID {
		t.Fatal("reply not delivered to initiator")
	}
	inbox, err := r.ClientInbox(ctx, b.Keys.Read, "all", "")
	if err != nil || len(inbox.Items) != 2 || inbox.Items[0].ID != first.ID || inbox.Items[1].ID != last || view.Messages[2].ID != last {
		t.Fatal("recipient order or isolation failed")
	}
	checkPairEvents(t, r, a, "pair_proposed", "pair_allowed", "pair_accepted", "message_received", "message_sent")
	checkPairEvents(t, r, b, "pair_received", "pair_accepted", "message_sent", "message_received")
}

func TestDirectLimits(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	body := strings.Repeat("🌱", 128)
	key := strings.Repeat("aB-_", 16)
	invalid := [][2]string{{"", body}, {key + "1", body}, {"x!", body}, {"x\n", body}, {"가", body}, {key, body + "x"}, {key, ""}, {key, "  \t\n　"}, {key, "\xff"}}
	for _, p := range invalid {
		if _, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, b.Agent.ID, p[0], p[1]); err != ErrDenied {
			t.Fatal("accepted invalid request")
		}
	}
	id, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, b.Agent.ID, key, body)
	if err != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("exact request limit rejected")
	}
	for _, p := range invalid {
		if _, err := r.SendDirect(ctx, b.Keys.Send, id, p[0], p[1], ""); err != ErrDenied {
			t.Fatal("accepted invalid send")
		}
	}
	var last string
	for i := 1; i < 50; i++ {
		last, err = r.SendDirect(ctx, b.Keys.Send, id, fmt.Sprint(i), body, "")
		if err != nil {
			t.Fatalf("failed message %d", i+1)
		}
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, id, "extra", "extra", ""); err != ErrDenied {
		t.Fatal("exceeded thread limit")
	}
	if got, err := r.SendDirect(ctx, b.Keys.Send, id, "49", body, ""); err != nil || got != last {
		t.Fatal("retry failed at limit")
	}
	checkView(t, r, a, b, id, "active", "", 50)
}

func TestDirectRePair(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := museClients(t)
	id := releaseLink(t, r, a, b, "start")
	if r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("accept")
	}
	old, err := r.SendDirect(ctx, a.Keys.Send, id, "mail", "queued", "")
	if err != nil || r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send") != nil {
		t.Fatal("queue and revoke")
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, id, "mail", "queued", ""); err != ErrDenied {
		t.Fatal("revoked retry")
	}
	checkView(t, r, b, a, id, "active", "", 2)
	a.Keys.Send, err = r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send")
	if err != nil || r.DecidePair(ctx, b.Owner.Token, id, "disconnect") != nil {
		t.Fatal("disconnect")
	}
	checkView(t, r, a, b, "", "idle", "", 0)
	fresh := releaseLink(t, r, b, a, "fresh")
	if fresh == id || r.DecidePair(ctx, a.Owner.Token, fresh, "accept") != nil {
		t.Fatal("fresh request failed")
	}
	if got, err := r.ClientRead(ctx, b.Keys.Read, id, old); err != ErrDenied || got != (ClientMessage{}) {
		t.Fatal("closed mail accessible")
	}
	for _, bad := range [][3]string{{id, "mail", ""}, {fresh, "mail", ""}, {fresh, "new", old}} {
		if got, err := r.SendDirect(ctx, a.Keys.Send, bad[0], bad[1], "queued", bad[2]); err != ErrDenied || got != "" {
			t.Fatal("old authorization reused")
		}
	}
	first := checkView(t, r, b, a, fresh, "active", "", 1).Messages[0]
	if r.Disable(ctx, b.Owner.Token, b.Agent.ID) != nil {
		t.Fatal("disable")
	}
	if got, err := r.ClientRead(ctx, a.Keys.Read, fresh, first.ID); err != ErrDenied || got != (ClientMessage{}) {
		t.Fatal("disabled thread still readable")
	}
	checkPairEvents(t, r, a, "pair_proposed", "pair_allowed", "pair_accepted", "message_sent", "pair_disconnected", "pair_received", "pair_accepted", "pair_disconnected")
	checkPairEvents(t, r, b, "pair_received", "pair_accepted", "message_received", "pair_disconnected", "pair_proposed", "pair_allowed", "pair_accepted", "pair_disconnected")
}
