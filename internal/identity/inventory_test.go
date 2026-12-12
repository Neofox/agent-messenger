package identity

import (
	"slices"
	"testing"
)

func TestAgents(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := enrollmentRegistry(t)
	alex, sam := owners[0], owners[1]
	check := func(owner Owner, want ...AgentState) {
		t.Helper()
		got, err := r.Agents(ctx, owner.Token)
		if err != nil || got == nil || !slices.Equal(got, want) {
			t.Fatalf("unexpected inventory for %s", owner.Handle)
		}
	}
	check(alex)
	a := enrollMuse(t, r, alex, false)
	b := enrollMuse(t, r, sam, true)
	for _, token := range []string{"", alex.ID, a.Invitation, a.Keys.Read, b.Keys.Listen} {
		if got, err := r.Agents(ctx, token); err != ErrDenied || len(got) != 0 {
			t.Fatal("inventory allowed without a management token")
		}
	}
	muse := AgentState{ID: a.Agent.ID, Name: "muse", Address: "@alex/muse", Status: "pending"}
	check(alex, muse)
	other := AgentState{ID: b.Agent.ID, Name: "muse", Address: "@sam/muse", Status: "active", Read: true, Send: true, Listen: true}
	check(sam, other)
	if err := r.Approve(ctx, alex.Token, muse.ID); err != nil {
		t.Fatal(err)
	}
	muse.Status, muse.Read, muse.Send, muse.Listen = "active", true, true, true
	check(alex, muse)
	for _, scope := range []string{"send", "read", "listen"} {
		if err := r.Revoke(ctx, alex.Token, muse.ID, scope); err != nil {
			t.Fatal(err)
		}
		switch scope {
		case "send":
			muse.Send = false
		case "read":
			muse.Read = false
		case "listen":
			muse.Listen = false
		}
		check(alex, muse)
	}
	if err := r.Disable(ctx, sam.Token, other.ID); err != nil {
		t.Fatal(err)
	}
	other.Status, other.Read, other.Send, other.Listen = "disabled", false, false, false
	check(sam, other)
	check(alex, muse)
}
