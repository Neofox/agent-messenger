package identity

import (
	"fmt"
	"strings"
	"testing"
)

func TestDirectAccess(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	third, keys, err := r.Claim(ctx, mustInvite(t, r, b.Owner, "scout"))
	if err != nil || r.Approve(ctx, b.Owner.Token, third.ID) != nil {
		t.Fatal("enroll third agent")
	}
	id := request(t, r, a, b, "start")
	if r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("accept")
	}
	first := checkView(t, r, a, b, id, "active", "", 1).Messages[0]
	for _, bad := range []string{a.Owner.Token, b.Keys.Listen, b.Keys.Send, keys.Read} {
		if got, err := r.Incoming(ctx, bad, id); err != ErrDenied || got != nil {
			t.Fatal("read isolation failed")
		}
	}
	for _, bad := range []string{b.Owner.Token, b.Keys.Listen, b.Keys.Read, keys.Send} {
		if got, err := r.SendDirect(ctx, bad, id, "start", "reply", first.ID); err != ErrDenied || got != "" {
			t.Fatal("send isolation failed")
		}
	}
	if _, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, third.ID, "start", firstNote); err != ErrDenied {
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
	got, err := r.Incoming(ctx, a.Keys.Read, id)
	want := DirectMessage{ID: reply, SenderID: b.Agent.ID, Body: "reply", ReplyTo: first.ID, At: r.now()}
	if err != nil || len(got) != 1 || got[0] != want || view.Messages[1] != want {
		t.Fatal("reply not delivered to initiator")
	}
	got, err = r.Incoming(ctx, b.Keys.Read, id)
	if err != nil || len(got) != 2 || got[0] != first || got[1].ID != last || got[1] != view.Messages[2] {
		t.Fatal("recipient order or isolation failed")
	}
	checkPairEvents(t, r, a, "pair_requested", "pair_accepted", "message_received", "message_sent")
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
	r, a, b, _ := muses(t)
	id := request(t, r, a, b, "start")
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
	fresh := request(t, r, b, a, "fresh")
	if fresh == id || r.DecidePair(ctx, a.Owner.Token, fresh, "accept") != nil {
		t.Fatal("fresh request failed")
	}
	if got, err := r.Incoming(ctx, b.Keys.Read, id); err != ErrDenied || got != nil {
		t.Fatal("closed mail accessible")
	}
	for _, bad := range [][3]string{{id, "mail", ""}, {fresh, "mail", ""}, {fresh, "new", old}} {
		if got, err := r.SendDirect(ctx, a.Keys.Send, bad[0], bad[1], "queued", bad[2]); err != ErrDenied || got != "" {
			t.Fatal("old authorization reused")
		}
	}
	checkView(t, r, b, a, fresh, "active", "", 1)
	if r.Disable(ctx, b.Owner.Token, b.Agent.ID) != nil {
		t.Fatal("disable")
	}
	if got, err := r.Incoming(ctx, a.Keys.Read, fresh); err != ErrDenied || got != nil {
		t.Fatal("disabled thread still readable")
	}
	checkPairEvents(t, r, a, "pair_requested", "pair_accepted", "message_sent", "pair_disconnected", "pair_received", "pair_accepted", "pair_disconnected")
	checkPairEvents(t, r, b, "pair_received", "pair_accepted", "message_received", "pair_disconnected", "pair_requested", "pair_accepted", "pair_disconnected")
}
