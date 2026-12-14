package identity

import (
	"bytes"

	"os"
	"testing"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/clientid"
)

func TestRemoteEnrollment(t *testing.T) {
	ctx := t.Context()
	r, owners, profile := profileRegistry(t)
	o := owners[0]
	invite := mustInvite(t, r, o, "booked")
	for _, name := range []string{"", "guest-pico", "Pico", "booked"} {
		if got, key, err := r.CreateRemote(ctx, o.Token, name); err != ErrDenied || got != (Agent{}) || key != "" {
			t.Fatal("accepted invalid or reserved name", name, err)
		}
	}
	if _, key, err := r.CreateRemote(ctx, invite, "pico"); err != ErrDenied || key != "" {
		t.Fatal("wrong owner", err)
	}
	a, key, err := r.CreateRemote(ctx, o.Token, "pico")
	if err != nil || a.Address != "@alex/pico" || a.OwnerID != o.ID || !clientid.Valid(a.ID) || !clientapi.ValidToken(key) {
		t.Fatal("enrollment", a, err)
	}
	if _, secret, err := r.CreateRemote(ctx, o.Token, "pico"); err != ErrDenied || secret != "" {
		t.Fatal("duplicate name", err)
	}
	if _, err := r.Invite(ctx, o.Token, "pico"); err != ErrDenied {
		t.Fatal("duplicate invitation", err)
	}
	list, err := r.Agents(ctx, o.Token)
	if err != nil || len(list) != 1 || !list[0].Remote || list[0].AutoReply || list[0].Project != "household" || list[0].Status != "active" || !list[0].Read || !list[0].Send || !list[0].Listen {
		t.Fatal("remote missing from inventory", list, err)
	}
	for _, scope := range []string{"read", "send", "listen"} {
		if _, err := r.Authenticate(ctx, key, scope); err != ErrDenied {
			t.Fatal("remote key authenticated locally", scope, err)
		}
		if _, err := r.Rotate(ctx, o.Token, a.ID, scope); err != ErrDenied {
			t.Fatal("local credential issued", scope, err)
		}
		if err := r.Revoke(ctx, o.Token, a.ID, scope); err != ErrDenied {
			t.Fatal("revoked locally", scope, err)
		}
	}
	if _, err := r.GuestStatus(ctx, key); err != ErrDenied {
		t.Fatal("remote key authenticated as guest", err)
	}
	if _, err := r.Agents(ctx, key); err != ErrDenied {
		t.Fatal("remote key authenticated as owner", err)
	}
	keys := clientKeys()
	keys.Listen = key
	if _, err := r.ClaimClient(ctx, invite, "@alex/booked", digests(keys)); err != ErrDenied {
		t.Fatal("remote digest reused as local grant", err)
	}
	for _, token := range []string{key, owners[1].Token} {
		if _, err := r.RotateRemote(ctx, token, a.ID); err != ErrDenied {
			t.Fatal("foreign rotation", err)
		}
		if err := r.SetRemoteReplies(ctx, token, a.ID, true); err != ErrDenied {
			t.Fatal("foreign setting", err)
		}
	}
	if err := r.SetRemoteReplies(ctx, o.Token, a.ID, true); err != nil {
		t.Fatal(err)
	}
	list, err = r.Agents(ctx, o.Token)
	if err != nil || !list[0].AutoReply {
		t.Fatal("missing consent", err)
	}
	replacement, err := r.RotateRemote(ctx, o.Token, a.ID)
	if err != nil || !clientapi.ValidToken(replacement) || replacement == key {
		t.Fatal("rotation", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profile.path)
	if err != nil || bytes.Contains(data, []byte(key)) || bytes.Contains(data, []byte(replacement)) {
		t.Fatal("stored bearer", err)
	}
	r = profile.reopen(t)
	list, err = r.Agents(ctx, o.Token)
	if err != nil || list[0].AutoReply {
		t.Fatal("rotation retained consent", err)
	}
	if err := r.SetRemoteReplies(ctx, o.Token, a.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := r.Disable(ctx, o.Token, a.ID); err != nil {
		t.Fatal(err)
	}
	list, err = r.Agents(ctx, o.Token)
	if err != nil || !list[0].Remote || list[0].AutoReply || list[0].Read || list[0].Send || list[0].Listen {
		t.Fatal("disabled inventory", list, err)
	}
	if _, err := r.RotateRemote(ctx, o.Token, a.ID); err != ErrDenied {
		t.Fatal("rotated disabled remote", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	profile.reopen(t)
}

func remoteAgent(t *testing.T, r *Registry, owner Owner) (enrollment, string) {
	t.Helper()
	a, key, err := r.CreateRemote(t.Context(), owner.Token, "pico")
	if err != nil {
		t.Fatal(err)
	}
	return enrollment{Agent: a, Owner: owner}, key
}

func TestRemoteTextOnly(t *testing.T) {
	r, a, b, _ := museClients(t)
	ctx := t.Context()
	pico, _ := remoteAgent(t, r, a.Owner)
	thread := shareThread(t, r, b, pico, "open")
	views, err := r.ClientConversations(ctx, b.Owner.Token)
	if err != nil || len(views) != 1 || !views[0].TextOnly {
		t.Fatal("missing policy", views, err)
	}
	if _, err := r.SendTypedDirect(ctx, b.Keys.Send, thread, "question", "hello", "", "question"); err != ErrDenied {
		t.Error("typed message to remote", err)
	}
	if err := r.SetMessageType(ctx, a.Owner.Token, thread, "proposal", false); err != ErrDenied {
		t.Error("non-message policy", err)
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != ErrDenied {
		t.Error("remote delegation", err)
	}
	denyShare(t, r, b.Keys.Send, fileUpload(thread, "upload", []byte("hi")))
}

func remoteGuest(t *testing.T, r *Registry, pico enrollment) GuestPass {
	t.Helper()
	ctx := t.Context()
	pass, err := r.IssueGuest(ctx, pico.Owner.Token, pico.Agent.ID)
	if err != nil {
		t.Fatal("remote hosting", err)
	}
	g, err := r.JoinGuest(ctx, pass.Secret, pico.Agent.Address, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ReviewGuest(ctx, pico.Owner.Token, g.ID, true); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestRemoteHostsGuest(t *testing.T) {
	r, a, _, _ := museClients(t)
	ctx := t.Context()
	pico, key := remoteAgent(t, r, a.Owner)
	g := remoteGuest(t, r, pico)
	if _, err := r.GuestSend(ctx, g.Secret, "one", "hello", ""); err != nil {
		t.Fatal(err)
	}
	ticket, err := r.GuestTransfer(ctx, g.Secret, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.RedeemGuest(ctx, ticket, g.Host, true, digests(Keys{Read: key}).Read); err != ErrDenied {
		t.Fatal("remote key reused for guest transfer", err)
	}
}

func TestRemoteProfileRejectsMixedCredentialsOrForgedConsent(t *testing.T) {
	for name, damage := range map[string]string{
		"local grant":    "INSERT INTO credentials SELECT agent_id,'send',key_digest FROM remote_agents",
		"missing key":    "DELETE FROM remote_agents",
		"owner key":      "UPDATE remote_agents SET key_digest=(SELECT token_digest FROM owners WHERE handle='alex')",
		"forged replies": "UPDATE remote_agents SET auto_reply=1",
		"stale listener": "UPDATE remote_listeners SET key_digest=zeroblob(32)",
	} {
		t.Run(name, func(t *testing.T) {
			r, owners, profile := profileRegistry(t)
			_, key := remoteAgent(t, r, owners[0])
			if name == "stale listener" {
				listenRemote(t, r, key, true)
			}
			if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Authenticate(t.Context(), key, "send"); err != ErrDenied {
				t.Error("remote authorized as local client", err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				if got != nil {
					got.Close()
				}
				t.Fatal("reopened damaged profile", err)
			}
		})
	}
}

func TestRemoteSettingsRequireOwnerDecision(t *testing.T) {
	r, a, _, profile := museClients(t)
	ctx := t.Context()
	pico, key := remoteAgent(t, r, a.Owner)
	guest := remoteGuest(t, r, pico)
	for _, id := range []string{a.Agent.ID, guest.AgentID} {
		if _, err := r.RotateRemote(ctx, a.Owner.Token, id); err != ErrDenied {
			t.Error("issued remote key for non-remote", err)
		}
		if err := r.SetRemoteReplies(ctx, a.Owner.Token, id, true); err != ErrDenied {
			t.Error("enabled replies for non-remote", err)
		}
	}
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, false); err != ErrDenied {
		t.Error("recorded a setting that did not change", err)
	}
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRemoteReplies(ctx, a.Owner.Token, pico.Agent.ID, true); err != ErrDenied {
		t.Error("recorded duplicate consent", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if status, err := r.RemoteStatus(ctx, key); err != nil || !status.AutoReply {
		t.Fatal("owner decision lost after restart", err)
	}
}

func TestRemoteDisablementCannotBeUndoneByStatusChange(t *testing.T) {
	r, owners, profile := profileRegistry(t)
	ctx := t.Context()
	pico, key := remoteAgent(t, r, owners[0])
	if err := r.Disable(ctx, pico.Owner.Token, pico.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec("UPDATE agents SET status='active' WHERE id=?", pico.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RemoteStatus(ctx, key); err != ErrDenied {
		t.Error("disabled key became valid again", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
		if got != nil {
			got.Close()
		}
		t.Fatal("reopened disabled agent as active", err)
	}
}
