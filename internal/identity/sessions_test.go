package identity

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"testing"
	"time"
)

func registration(handle, id, code string) PasskeyUpdate {
	digest := sha256.Sum256([]byte(code))
	return PasskeyUpdate{
		Handle: handle, Kind: "setup", CredentialID: []byte(id),
		CredentialJSON: []byte("{}"), NextRecoveryDigest: digest[:],
	}
}

func mustCommit(t *testing.T, r *Registry, u PasskeyUpdate) Session {
	t.Helper()
	s, err := r.CommitPasskey(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(s.Token)
	if err != nil || len(raw) != 32 || s.ID == "" || s.ID == s.Token || s.Handle != u.Handle || !s.Expires.Equal(r.now().Add(12*time.Hour)) {
		t.Fatal("invalid issued session")
	}
	requireSession(t, r, s)
	return s
}

func requireSession(t *testing.T, r *Registry, s Session) {
	t.Helper()
	got, err := r.ResolveSession(t.Context(), s.Token)
	s.Token = ""
	if err != nil || got != s {
		t.Fatal("session lookup failed or leaked token")
	}
}

func denySession(t *testing.T, r *Registry, token string) {
	t.Helper()
	if got, err := r.ResolveSession(t.Context(), token); err != ErrDenied || got != (Session{}) {
		t.Fatal("unexpected session access")
	}
}

func TestPasskeySessions(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	account, err := r.Account(ctx, "alex")
	if err != nil || account.ID != owners[0].ID || account.Handle != "alex" || account.Revision != 0 || len(account.Passkeys) != 0 {
		t.Fatal("missing or already enrolled account")
	}
	denyCommit := func(u PasskeyUpdate) {
		t.Helper()
		if s, err := r.CommitPasskey(ctx, u); err != ErrDenied || s != (Session{}) {
			t.Fatal("invalid passkey change was not denied cleanly")
		}
	}
	code, replacement := newToken(), newToken()
	setup := registration("alex", "first", code)
	for _, kind := range []string{"login", "recover", "other"} {
		bad := setup
		bad.Kind = kind
		denyCommit(bad)
	}
	if _, err := r.CheckRecovery(ctx, "alex", code); err != ErrDenied {
		t.Fatal("accepted code before enrollment")
	}
	first := mustCommit(t, r, setup)
	denySession(t, r, first.ID)
	denyCommit(setup)
	denyCommit(registration("sam", "first", newToken()))
	sam := mustCommit(t, r, registration("sam", "second", newToken()))
	for handle, wrong := range map[string]string{"alex": replacement, "sam": code} {
		got, err := r.CheckRecovery(ctx, handle, wrong)
		if err != ErrDenied || got.ID != "" || len(got.Passkeys) != 0 {
			t.Fatal("wrong code disclosed account")
		}
	}
	login := PasskeyUpdate{Handle: "alex", Kind: "login", Revision: 1, CredentialID: []byte("first"), CredentialJSON: []byte(`{"counter":1}`)}
	second := mustCommit(t, r, login)
	denyCommit(login)
	got, err := r.CheckRecovery(ctx, "alex", code)
	if err != nil || got.Revision != 2 || got.ID != owners[0].ID || !bytes.Equal(got.Passkeys[0].CredentialJSON, login.CredentialJSON) {
		t.Fatal("login lost recovery or credential changes")
	}
	recovery := registration("alex", "third", replacement)
	recovery.Kind, recovery.Revision = "recover", got.Revision
	bad := recovery
	bad.Kind = "setup"
	denyCommit(bad)
	bad = recovery
	bad.CredentialID = []byte("second")
	denyCommit(bad)
	bad.CredentialID = []byte("first")
	denyCommit(bad)
	bad = recovery
	bad.NextRecoveryDigest = setup.NextRecoveryDigest
	denyCommit(bad)
	requireSession(t, r, first)
	requireSession(t, r, second)
	fresh := mustCommit(t, r, recovery)
	denySession(t, r, first.Token)
	denySession(t, r, second.Token)
	requireSession(t, r, sam)
	stale := registration("alex", "fourth", newToken())
	stale.Kind, stale.Revision = "recover", 2
	denyCommit(stale)
	login.Revision = 3
	denyCommit(login)
	if _, err := r.CheckRecovery(ctx, "alex", code); err != ErrDenied {
		t.Fatal("old code survived recovery")
	}
	if got, err := r.CheckRecovery(ctx, "alex", replacement); err != nil || got.Revision != 3 || !bytes.Equal(got.Passkeys[0].CredentialID, recovery.CredentialID) {
		t.Fatal("replacement was not committed")
	}
	login.CredentialID = recovery.CredentialID
	other := mustCommit(t, r, login)
	if err := r.EndSession(ctx, fresh.Token); err != nil {
		t.Fatal(err)
	}
	denySession(t, r, fresh.Token)
	requireSession(t, r, other)
	r.now = func() time.Time { return sam.Expires.Add(-time.Nanosecond) }
	requireSession(t, r, sam)
	r.now = func() time.Time { return sam.Expires }
	denySession(t, r, sam.Token)
	login.Revision = 4
	mustCommit(t, r, login)
	var count int
	if err := r.db.QueryRow("SELECT count(*) FROM owner_sessions").Scan(&count); err != nil || count != 1 {
		t.Fatal("expired sessions retained after next completion")
	}
}

func TestProfileSecrets(t *testing.T) {
	ctx := t.Context()
	r, _, profile := profileRegistry(t)
	owners, err := r.ResumeProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	code := newToken()
	session := mustCommit(t, r, registration("alex", "first", code))
	digest := sha256.Sum256([]byte(session.Token))
	var stored []byte
	if err := r.db.QueryRowContext(ctx, "SELECT token_digest FROM owner_sessions WHERE id = ?", session.ID).Scan(&stored); err != nil || !bytes.Equal(stored, digest[:]) {
		t.Fatal("session digest mismatch")
	}
	for _, file := range []string{profile.path, profile.path + "-wal"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range owners {
			for _, secret := range []string{o.Token, code, session.Token} {
				if bytes.Contains(data, []byte(secret)) {
					t.Fatal("plaintext secret in profile")
				}
			}
		}
	}
}

func TestPasskeyRace(t *testing.T) {
	ctx := t.Context()
	r, _, profile := profileRegistry(t)
	other := profile.reopen(t)
	other.now = r.now
	mustCommit(t, r, registration("alex", "current", newToken()))
	type result struct {
		session Session
		err     error
	}
	done := make(chan result, 2)
	start := make(chan struct{})
	for _, store := range []*Registry{r, other} {
		go func() {
			<-start
			s, err := store.CommitPasskey(ctx, PasskeyUpdate{Handle: "alex", Kind: "login", Revision: 1, CredentialID: []byte("current"), CredentialJSON: []byte("{}")})
			done <- result{s, err}
		}()
	}
	close(start)
	win, lose := <-done, <-done
	if win.err != nil {
		win, lose = lose, win
	}
	if win.err != nil || lose.err != ErrDenied || lose.session != (Session{}) {
		t.Fatal("expected exactly one successful completion")
	}
	requireSession(t, r, win.session)
}

func TestPasskeyRollback(t *testing.T) {
	ctx := t.Context()
	r, _, _ := profileRegistry(t)
	code := newToken()
	s := mustCommit(t, r, registration("alex", "original", code))
	if _, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_session BEFORE INSERT ON owner_sessions
		BEGIN SELECT RAISE(ABORT, 'test'); END`); err != nil {
		t.Fatal(err)
	}
	u := registration("alex", "replacement", newToken())
	u.Kind, u.Revision = "recover", 1
	if got, err := r.CommitPasskey(ctx, u); err != errStore || got != (Session{}) {
		t.Fatal("failed commit returned session or diagnostics")
	}
	requireSession(t, r, s)
	if got, err := r.CheckRecovery(ctx, "alex", code); err != nil || got.Revision != 1 || string(got.Passkeys[0].CredentialID) != "original" {
		t.Fatal("failed commit affected previous credential or code")
	}
}

func TestPasskeyBoundAndReopen(t *testing.T) {
	r, _, profile := profileRegistry(t)
	ctx := t.Context()
	code := newToken()
	session := mustCommit(t, r, registration("alex", "original", code))
	add := PasskeyUpdate{Kind: "add", Handle: "alex", Revision: 1, CredentialJSON: []byte("{}")}
	for i := range MaxPasskeys {
		add.CredentialID = []byte{byte(i + 1)}
		account, err := r.ManagePasskey(ctx, add, session.Token, session.ID, "")
		if i == MaxPasskeys-1 {
			if err != ErrDenied || account.ID != "" {
				t.Fatal("credential bound ignored")
			}
		} else if err != nil || len(account.Passkeys) != i+2 {
			t.Fatal("could not add passkey", err)
		}
		add.Revision++
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := profile.reopen(t)
	account, err := reopened.CheckRecovery(ctx, "alex", code)
	if err != nil || len(account.Passkeys) != MaxPasskeys || account.Revision != MaxPasskeys {
		t.Fatal("invalid stored credentials after restart")
	}
	requireSession(t, reopened, session)
	if _, err := reopened.db.Exec(`DELETE FROM owner_passkeys`); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenProfile(profile.path, profile.marker); s != nil || err == nil {
		t.Fatal("opened profile missing enrolled passkeys")
	}
}
