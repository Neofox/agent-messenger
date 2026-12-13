package identity

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"os"
	"testing"
	"time"
)

func approvedGuest(t *testing.T, r *Registry, host enrollment) (GuestPass, string) {
	t.Helper()
	ctx := t.Context()
	pass, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.JoinGuest(ctx, pass.Secret, pass.Host, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ReviewGuest(ctx, host.Owner.Token, g.ID, true); err != nil {
		t.Fatal(err)
	}
	links, err := r.ClientThreads(ctx, host.Keys.Read)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		if link.Peer == g.Address {
			return g, link.ThreadID
		}
	}
	t.Fatal("missing guest room")
	return GuestPass{}, ""
}

func listenGuest(t *testing.T, r *Registry, key string, reconnect bool) GuestLease {
	t.Helper()
	lease, err := r.ListenGuest(t.Context(), key, reconnect)
	want := r.now().UTC().Truncate(time.Second).Add(24 * time.Hour)
	if err != nil || lease.PublicKey == "" || lease.ExpiresAt != want || lease.AutoReconnect != reconnect {
		t.Fatal("unexpected initial lease", lease, err)
	}
	return lease
}

func checkGuestStates(t *testing.T, r *Registry, want map[GuestLease]GuestWakeState) {
	t.Helper()
	proofs, err := r.GuestProofs(t.Context(), r.now())
	if err != nil || len(proofs) != len(want) {
		t.Fatalf("got %d proofs, %v, want %d", len(proofs), err, len(want))
	}
	for _, proof := range proofs {
		key := base64.RawURLEncoding.EncodeToString(proof.Signer.Public().(ed25519.PublicKey))
		if state, ok := want[proof.Lease]; !ok || state != proof.State || key != proof.Lease.PublicKey {
			t.Fatal("unexpected guest proof", proof.Lease, proof.State)
		}
		delete(want, proof.Lease)
	}
}

func denyGuestDelivery(t *testing.T, r *Registry, key, public string) {
	t.Helper()
	if got, err := r.CurrentGuestLease(t.Context(), key); err != ErrDenied || got != (GuestLease{}) {
		t.Fatal("unexpected enrollment", got, err)
	}
	if items, err := r.GuestCheck(t.Context(), key, public); err != ErrDenied || items != nil {
		t.Fatal("unauthorized read", err)
	}
}

func TestGuestDeliveryRequiresSeparateConsent(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	pass, err := r.IssueGuest(ctx, host.Owner.Token, host.Agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.JoinGuest(ctx, pass.Secret, pass.Host, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", pass.Secret, host.Keys.Listen, g.Secret} {
		if _, err := r.ListenGuest(ctx, key, true); err != ErrDenied {
			t.Fatal("listener before approval", err)
		}
		if err := r.UnlistenGuest(ctx, key, newToken()); err != ErrDenied {
			t.Fatal("unlisten before approval", err)
		}
		denyGuestDelivery(t, r, key, newToken())
	}
	if err := r.ReviewGuest(ctx, host.Owner.Token, g.ID, true); err != nil {
		t.Fatal(err)
	}
	denyGuestDelivery(t, r, g.Secret, "")
	checkGuestStates(t, r, nil)

	other, _ := approvedGuest(t, r, host)
	foreign := listenGuest(t, r, other.Secret, true)
	old := listenGuest(t, r, g.Secret, true)
	current := listenGuest(t, r, g.Secret, false)
	for _, wrong := range []string{"", old.PublicKey, foreign.PublicKey} {
		if items, err := r.GuestCheck(ctx, g.Secret, wrong); err != ErrDenied || items != nil {
			t.Fatal("read with wrong public key", err)
		}
	}
	if err := r.UnlistenGuest(ctx, g.Secret, old.PublicKey); err != nil {
		t.Fatal("stale cleanup", err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{current: GuestQuiet, foreign: GuestQuiet})
	for range 2 {
		if err := r.UnlistenGuest(ctx, g.Secret, current.PublicKey); err != nil {
			t.Fatal("cleanup", err)
		}
	}
	denyGuestDelivery(t, r, g.Secret, current.PublicKey)
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{foreign: GuestQuiet})
}

func TestGuestDeliveryRecoversOnlyUnreadHostText(t *testing.T) {
	ctx := t.Context()
	r, host, _, profile := museClients(t)
	now := r.now().Truncate(time.Second).Add(750 * time.Millisecond)
	r.now = func() time.Time { return now }
	g, thread := approvedGuest(t, r, host)
	fixed, _ := approvedGuest(t, r, host)
	standing := listenGuest(t, r, g.Secret, true)
	day := listenGuest(t, r, fixed.Secret, false)
	outgoing, err := r.GuestSend(ctx, g.Secret, "guest", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestQuiet, day: GuestQuiet})
	answer, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", outgoing)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profile.path)
	if err != nil || bytes.Contains(data, []byte(g.Secret)) || bytes.Contains(data, []byte(fixed.Secret)) {
		t.Fatal("guest bearer in registry", err)
	}
	r = profile.reopen(t)
	r.now = func() time.Time { return now }
	now = day.ExpiresAt.Add(-time.Nanosecond)
	if _, err := r.ResumeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := r.CurrentGuestLease(ctx, fixed.Secret); err != nil || got != day {
		t.Fatal("fixed lease changed on restart", got, err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestWaitingMail, day: GuestQuiet})
	now = day.ExpiresAt
	denyGuestDelivery(t, r, fixed.Secret, day.PublicKey)
	standing.ExpiresAt = day.ExpiresAt.Add(24 * time.Hour)
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestWaitingMail})
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	// Resume partway into a later day without a tick at any missed boundary.
	now = day.ExpiresAt.Add(4*24*time.Hour + 3*time.Hour)
	r = profile.reopen(t)
	r.now = func() time.Time { return now }
	standing.ExpiresAt = day.ExpiresAt.Add(5 * 24 * time.Hour)
	if got, err := r.CurrentGuestLease(ctx, g.Secret); err != nil || got != standing {
		t.Fatal("lost original renewal boundary", got, err)
	}
	items, err := r.GuestCheck(ctx, g.Secret, standing.PublicKey)
	if err != nil || len(items) != 1 || items[0].ID != answer || items[0].ReplyTo != outgoing || items[0].Body != "welcome" {
		t.Fatal("automated read", err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestWaitingMail})
	if err := r.GuestAck(ctx, g.Secret, answer); err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{standing: GuestQuiet})
	if items, err := r.GuestCheck(ctx, g.Secret, standing.PublicKey); err != nil || len(items) != 0 {
		t.Fatal("acknowledged text", err)
	}
	now = day.ExpiresAt.Add(-time.Second)
	denyGuestDelivery(t, r, fixed.Secret, day.PublicKey)
}

func TestGuestDeliveryPublicData(t *testing.T) {
	r, host, _, _ := museClients(t)
	g, _ := approvedGuest(t, r, host)
	lease := listenGuest(t, r, g.Secret, false)
	data, err := json.Marshal(lease)
	var fields map[string]any
	if err != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 3 || fields["publicKey"] != lease.PublicKey ||
		fields["expiresAt"] != lease.ExpiresAt.Format(time.RFC3339) || fields["autoReconnect"] != false {
		t.Fatal("unexpected public lease fields", err)
	}
	proofs, err := r.GuestProofs(t.Context(), r.now())
	if err != nil || len(proofs) != 1 {
		t.Fatal("missing proof", err)
	}
	data, err = json.Marshal(proofs[0])
	fields = nil
	if err != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 2 || bytes.Contains(bytes.ToLower(data), []byte("signer")) {
		t.Fatal("exposed private signer", err)
	}
}

func TestGuestDeliveryStopsRequireNewConsent(t *testing.T) {
	ctx := t.Context()
	r, host, other, _ := museClients(t)
	g, thread := approvedGuest(t, r, host)
	peer, _ := approvedGuest(t, r, other)
	unaffected := listenGuest(t, r, peer.Secret, true)
	id, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, stop := range []struct{ scope, target string }{
		{"thread", thread}, {"agent", host.Agent.ID}, {"agent", g.AgentID}, {"project", "household"},
	} {
		lease := listenGuest(t, r, g.Secret, true)
		stopDelivery(t, r, host, stop.scope, stop.target, true)
		denyGuestDelivery(t, r, g.Secret, lease.PublicKey)
		if _, err := r.ListenGuest(ctx, g.Secret, false); err != ErrDenied {
			t.Fatal("enrolled through stop", err)
		}
		if items, err := r.GuestInbox(ctx, g.Secret); err != nil || len(items) != 1 || items[0].ID != id {
			t.Fatal("manual read during stop", err)
		}
		stopDelivery(t, r, host, stop.scope, stop.target, false)
		denyGuestDelivery(t, r, g.Secret, lease.PublicKey)
		checkGuestStates(t, r, map[GuestLease]GuestWakeState{unaffected: GuestQuiet})
	}
	lease := listenGuest(t, r, g.Secret, true)
	stopDelivery(t, r, host, "thread", thread, true)
	if err := r.UnlistenGuest(ctx, g.Secret, lease.PublicKey); err != nil {
		t.Fatal("cleanup during stop", err)
	}
}

func TestGuestDeliveryTransferAndRevocation(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	g, thread := approvedGuest(t, r, host)
	original := listenGuest(t, r, g.Secret, true)
	if _, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", ""); err != nil {
		t.Fatal(err)
	}
	ticket, err := r.GuestTransfer(ctx, g.Secret, true)
	if err != nil {
		t.Fatal(err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{original: GuestWaitingMail})
	key := newToken()
	if _, err := r.RedeemGuest(ctx, ticket, g.Host, true, digests(Keys{Read: key}).Read); err != nil {
		t.Fatal(err)
	}
	denyGuestDelivery(t, r, key, original.PublicKey)
	denyGuestDelivery(t, r, g.Secret, original.PublicKey)
	checkGuestStates(t, r, nil)
	next := listenGuest(t, r, key, true)
	if err := r.UnlistenGuest(ctx, g.Secret, next.PublicKey); err != ErrDenied {
		t.Fatal("old credential accepted", err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{next: GuestWaitingMail})
	if err := r.ReviewGuest(ctx, host.Owner.Token, g.ID, false); err != nil {
		t.Fatal(err)
	}
	denyGuestDelivery(t, r, key, next.PublicKey)
	checkGuestStates(t, r, nil)
}

func TestGuestDeliveryRejectsMismatchedEnrollment(t *testing.T) {
	for _, field := range []string{"pass_id", "thread_id", "key_digest"} {
		t.Run(field, func(t *testing.T) {
			r, host, _, profile := museClients(t)
			g, _ := approvedGuest(t, r, host)
			other, thread := approvedGuest(t, r, host)
			lease := listenGuest(t, r, g.Secret, true)
			values := map[string]any{"pass_id": other.ID, "thread_id": thread, "key_digest": tokenDigest(other.Secret)}
			if _, err := r.db.Exec("UPDATE guest_listeners SET "+field+" = ?", values[field]); err != nil {
				t.Fatal(err)
			}
			denyGuestDelivery(t, r, g.Secret, lease.PublicKey)
			denyGuestDelivery(t, r, other.Secret, lease.PublicKey)
			checkGuestStates(t, r, nil)
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				t.Fatal("reopened profile with corrupted listener", err)
			}
		})
	}
}

func TestGuestDeliveryRetentionAndCancellation(t *testing.T) {
	ctx := t.Context()
	r, host, _, _ := museClients(t)
	if err := r.SetRetention(ctx, host.Owner.Token, Retention{Messages: "1d", Files: "1d"}); err != nil {
		t.Fatal(err)
	}
	g, thread := approvedGuest(t, r, host)
	lease := listenGuest(t, r, g.Secret, true)
	if _, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", ""); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := r.GuestProofs(canceled, r.now()); err != context.Canceled || got != nil {
		t.Fatal("cancellation returned guest states", err)
	}
	checkGuestStates(t, r, map[GuestLease]GuestWakeState{lease: GuestWaitingMail})
	proofs, err := r.GuestProofs(ctx, r.now().Add(24*time.Hour))
	if err != nil || len(proofs) != 1 || proofs[0].State != GuestQuiet {
		t.Fatal("board ignored retention at its snapshot time", err)
	}
	if items, err := r.GuestCheck(ctx, g.Secret, lease.PublicKey); err != nil || len(items) != 0 {
		t.Fatal("expired text", err)
	}
}

func TestGuestDeliveryCapacity(t *testing.T) {
	ctx := t.Context()
	r, host, peer, profile := museClients(t)
	fixed, thread := approvedGuest(t, r, host)
	day := listenGuest(t, r, fixed.Secret, false)
	if err := r.SetRetention(ctx, host.Owner.Token, Retention{Messages: "1d", Files: "1d"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendDirect(ctx, host.Keys.Send, thread, "answer", "welcome", ""); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < GuestWakeSlots; i++ {
		g, _ := approvedGuest(t, r, host)
		listenGuest(t, r, g.Secret, true)
	}
	extra, _ := approvedGuest(t, r, peer)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	now := day.ExpiresAt.Add(-time.Hour)
	r.now = func() time.Time { return now }
	if lease, err := r.ListenGuest(ctx, extra.Secret, true); err != ErrWakeCapacity || lease != (GuestLease{}) {
		t.Fatal("capacity did not persist across restart", err)
	}
	replacement := listenGuest(t, r, fixed.Secret, false)
	if replacement.PublicKey == day.PublicKey {
		t.Fatal("explicit listen reused signing key")
	}
	now = day.ExpiresAt.Add(time.Hour)
	if _, err := r.ListenGuest(ctx, extra.Secret, true); err != ErrWakeCapacity {
		t.Fatal("replacement lost its slot", err)
	}
	now = day.ExpiresAt.Add(-time.Minute)
	if items, err := r.GuestInbox(ctx, fixed.Secret); err != nil || len(items) != 0 {
		t.Fatal("capacity denial rolled back retention", err)
	}
	now = replacement.ExpiresAt
	listenGuest(t, r, extra.Secret, true)
	denyGuestDelivery(t, r, fixed.Secret, replacement.PublicKey)
	if err := r.LeaveGuest(ctx, extra.Secret); err != nil {
		t.Fatal(err)
	}
	listenGuest(t, r, fixed.Secret, true)
}
