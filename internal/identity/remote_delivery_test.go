package identity

import (
	"fmt"
	"testing"
	"time"
)

func listenRemote(t *testing.T, r *Registry, key string, reconnect bool) GuestLease {
	t.Helper()
	lease, err := r.ListenRemote(t.Context(), key, reconnect)
	if err != nil || lease.PublicKey == "" || lease.AutoReconnect != reconnect || lease.ExpiresAt != r.now().UTC().Truncate(time.Second).Add(24*time.Hour) {
		t.Fatal("remote lease", lease, err)
	}
	return lease
}

func denyRemoteListener(t *testing.T, r *Registry, key, public string) {
	t.Helper()
	if got, err := r.CurrentRemoteLease(t.Context(), key); err != ErrDenied || got != (GuestLease{}) {
		t.Fatal("unexpected lease", got, err)
	}
	if got, err := r.RemoteCheck(t.Context(), key, public, ""); err != ErrDenied || got != nil {
		t.Fatal("automated read without matching listener", got, err)
	}
}

func TestRemoteDelivery(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := museClients(t)
	now := r.now().Truncate(time.Second).Add(450 * time.Millisecond)
	r.now = func() time.Time { return now }
	pico, key := remoteAgent(t, r, a.Owner)
	g := remoteGuest(t, r, pico)
	for _, bad := range []string{a.Owner.Token, a.Keys.Listen, g.Secret} {
		if _, err := r.ListenRemote(ctx, bad, true); err != ErrDenied {
			t.Fatal("non-remote enrollment", err)
		}
		denyRemoteListener(t, r, bad, "")
	}
	denyRemoteListener(t, r, key, "")
	checkGuestStates(t, r, nil)
	guestLease := listenGuest(t, r, g.Secret, true)
	old := listenRemote(t, r, key, true)
	current := listenRemote(t, r, key, false)
	for _, wrong := range []string{"", old.PublicKey, guestLease.PublicKey} {
		if _, err := r.RemoteCheck(ctx, key, wrong, ""); err != ErrDenied {
			t.Fatal("wrong public key", err)
		}
	}
	if err := r.UnlistenRemote(ctx, key, old.PublicKey); err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{current: GuestWaitingMail, guestLease: GuestQuiet})
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	r.now = func() time.Time { return now }
	if got, err := r.CurrentRemoteLease(ctx, key); err != nil || got != current {
		t.Fatal("lost consent", got, err)
	}
	got, err := r.RemoteCheck(ctx, key, current.PublicKey, "")
	if err != nil || len(got) != 1 || got[0].From != g.Address {
		t.Fatal("guest mail after restart", got, err)
	}
	room := got[0].ThreadID
	if err := r.RemoteAck(ctx, key, room, got[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RemoteSend(ctx, key, room, "intro", "welcome", ""); err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{current: GuestQuiet, guestLease: GuestWaitingMail})
	now = current.ExpiresAt
	denyRemoteListener(t, r, key, current.PublicKey)
	now = now.Add(-time.Second)
	denyRemoteListener(t, r, key, current.PublicKey)
	standing := listenRemote(t, r, key, true)
	now = standing.ExpiresAt.Add(3*24*time.Hour + time.Minute)
	standing.ExpiresAt = standing.ExpiresAt.Add(4 * 24 * time.Hour)
	if got, err := r.CurrentRemoteLease(ctx, key); err != nil || got != standing {
		t.Fatal("renewal changed cadence", got, err)
	}
	thread := shareThread(t, r, b, pico, "open")
	id, err := r.GuestSend(ctx, g.Secret, "hello", "hola", "")
	if err != nil {
		t.Fatal(err)
	}
	stopDelivery(t, r, b, "thread", thread, true)
	if got, err := r.RemoteCheck(ctx, key, standing.PublicKey, ""); err != nil || len(got) != 1 || got[0].ID != id {
		t.Fatal("stopped room visible", got, err)
	}
	if err := r.RemoteAck(ctx, key, room, id); err != nil {
		t.Fatal(err)
	}
	guestLease.ExpiresAt = guestLease.ExpiresAt.Add(5 * 24 * time.Hour)
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestQuiet, guestLease: GuestWaitingMail})
	stopDelivery(t, r, b, "thread", thread, false)
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestWaitingMail, guestLease: GuestWaitingMail})
	for range 2 {
		if err := r.UnlistenRemote(ctx, key, standing.PublicKey); err != nil {
			t.Fatal(err)
		}
	}
	denyRemoteListener(t, r, key, standing.PublicKey)
}

func TestRemoteWithdrawConsent(t *testing.T) {
	ctx := t.Context()
	r, a, _, profile := museClients(t)
	pico, key := remoteAgent(t, r, a.Owner)
	for _, stop := range []struct{ scope, target string }{{"agent", pico.Agent.ID}, {"project", "household"}} {
		lease := listenRemote(t, r, key, true)
		stopDelivery(t, r, a, stop.scope, stop.target, true)
		denyRemoteListener(t, r, key, lease.PublicKey)
		if _, err := r.ListenRemote(ctx, key, false); err != ErrDenied {
			t.Fatal("enrolled through stop", err)
		}
		stopDelivery(t, r, a, stop.scope, stop.target, false)
		denyRemoteListener(t, r, key, lease.PublicKey)
	}
	lease := listenRemote(t, r, key, true)
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "household", true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ListenRemote(ctx, key, false); err != ErrDenied {
		t.Fatal("enrolled during pause", err)
	}
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "household", false); err != nil {
		t.Fatal(err)
	}
	denyRemoteListener(t, r, key, lease.PublicKey)
	lease = listenRemote(t, r, key, true)
	replacement, err := r.RotateRemote(ctx, a.Owner.Token, pico.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{key, replacement} {
		denyRemoteListener(t, r, token, lease.PublicKey)
	}
	if _, err := r.RemoteStatus(ctx, key); err != ErrDenied {
		t.Fatal("retired key", err)
	}
	checkGuestStates(t, r, nil)
	lease = listenRemote(t, r, replacement, true)
	if err := r.Disable(ctx, a.Owner.Token, pico.Agent.ID); err != nil {
		t.Fatal(err)
	}
	denyRemoteListener(t, r, replacement, lease.PublicKey)
	checkGuestStates(t, r, nil)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	profile.reopen(t)
}

func TestRemoteSharesGuestCapacity(t *testing.T) {
	ctx := t.Context()
	r, a, _, _ := museClients(t)
	pico, key := remoteAgent(t, r, a.Owner)
	for i := 1; i < GuestWakeSlots; i++ {
		_, k, err := r.CreateRemote(ctx, a.Owner.Token, fmt.Sprintf("agent%d", i))
		if err != nil {
			t.Fatal(err)
		}
		listenRemote(t, r, k, true)
	}
	guest := remoteGuest(t, r, pico)
	lease := listenGuest(t, r, guest.Secret, true)
	if _, err := r.ListenRemote(ctx, key, true); err != ErrWakeCapacity {
		t.Fatal("guest slot taken by remote", err)
	}
	if err := r.UnlistenGuest(ctx, guest.Secret, lease.PublicKey); err != nil {
		t.Fatal(err)
	}
	listenRemote(t, r, key, true)
	listenRemote(t, r, key, false)
	if _, err := r.ListenGuest(ctx, guest.Secret, true); err != ErrWakeCapacity {
		t.Fatal("remote slot taken by guest", err)
	}
}

func TestRemoteBoardAppliesPeerRetention(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := museClients(t)
	now := r.now()
	r.now = func() time.Time { return now }
	if err := r.SetRetention(ctx, b.Owner.Token, Retention{Messages: "1d", Files: "1d"}); err != nil {
		t.Fatal(err)
	}
	pico, key := remoteAgent(t, r, a.Owner)
	thread := shareThread(t, r, b, pico, "open")
	lease := listenRemote(t, r, key, true)
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, true); err != nil {
		t.Fatal(err)
	}
	items, err := r.RemoteCheck(ctx, key, lease.PublicKey, "")
	if err != nil || len(items) != 1 {
		t.Fatal("missing pending source", err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{lease: GuestWaitingMail})
	expired, err := r.GuestProofs(ctx, now.Add(24*time.Hour))
	if err != nil || len(expired) != 1 || expired[0].State != GuestQuiet {
		t.Fatal("expired mail woke listener", err)
	}
	if got, err := r.RemoteCheck(ctx, key, lease.PublicKey, ""); err != nil || len(got) != 0 {
		t.Fatal("expired mail returned after clock rollback", got, err)
	}
	if _, err := r.RemoteReply(ctx, key, lease.PublicKey, thread, items[0].ID, "late"); err != ErrDenied {
		t.Fatal("replied to expired source", err)
	}
	if err := r.RemoteAck(ctx, key, thread, items[0].ID); err != ErrDenied {
		t.Fatal("acknowledged expired source", err)
	}
}
