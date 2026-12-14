package identity

import (
	"bytes"
	"crypto/sha256"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestResumeProfile(t *testing.T) {
	for _, state := range []string{"pending", "active"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, profile := museClients(t)
			id := releaseLink(t, r, a, b, "start")
			if state == "active" {
				if err := r.DecidePair(ctx, b.Owner.Token, id, "accept"); err != nil {
					t.Fatal(err)
				}
				if _, err := r.SendDirect(ctx, b.Keys.Send, id, "reply", "test", ""); err != nil {
					t.Fatal(err)
				}
			}
			before, err := r.Conversation(ctx, a.Owner.Token, a.Agent.ID, b.Agent.ID)
			if err != nil {
				t.Fatal(err)
			}
			events := make(map[string][]Event)
			for _, e := range []enrollment{a, b} {
				events[e.Owner.Handle], err = r.Audit(ctx, e.Owner.Token)
				if err != nil {
					t.Fatal(err)
				}
			}
			session := mustCommit(t, r, registration("alex", "first", newToken()))
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenProfile(profile.path, profile.marker)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			reopened.now = r.now
			owners, err := reopened.ResumeProfile(ctx)
			if err != nil || len(owners) != 2 {
				t.Fatal("resume failed", err)
			}
			for i, e := range []enrollment{a, b} {
				o := owners[i]
				account, err := reopened.Account(ctx, o.Handle)
				if err != nil || o.Handle != e.Owner.Handle || account.ID != e.Owner.ID {
					t.Fatal("profile changed identity")
				}
				if _, err := reopened.Audit(ctx, e.Owner.Token); err != ErrDenied {
					t.Fatal("old management token still active")
				}
				if got, err := reopened.Audit(ctx, o.Token); err != nil || !slices.Equal(got, events[o.Handle]) {
					t.Fatal("resume changed activity")
				}
				for scope, key := range e.credentials() {
					checkAccess(t, reopened, key, scope, e.Agent)
				}
			}
			after, err := reopened.Conversation(ctx, owners[0].Token, a.Agent.ID, b.Agent.ID)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("conversation changed on resume")
			}
			requireSession(t, reopened, session)
		})
	}
}

func TestResumePreservesGrantDecisions(t *testing.T) {
	ctx := t.Context()
	r, a, b, profile := museClients(t)
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	owners, err := r.ResumeProfile(ctx)
	if err != nil || len(owners) != 2 {
		t.Fatal("resume failed", err)
	}
	for i, status := range []string{"active", "disabled"} {
		o := owners[i]
		got, err := r.Agents(ctx, o.Token)
		if err != nil || len(got) != 1 || got[0].Status != status || got[0].Send {
			t.Fatal("resume restored revoked or disabled grant")
		}
	}
}

func TestProfileFailsClosed(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := enrollmentRegistry(t)
	if got, err := r.ResumeProfile(ctx); err == nil || got != nil {
		t.Fatal("resumed unmarked profile")
	}
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if r.InitializeProfile(ctx) == nil {
		t.Fatal("reinitialized profile")
	}
	if _, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_resume BEFORE UPDATE ON owners
		WHEN OLD.handle = 'sam' BEGIN SELECT RAISE(ABORT, 'test'); END`); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ResumeProfile(ctx); err != errStore || got != nil {
		t.Fatal("failed resume returned credentials")
	}
	for _, owner := range owners {
		if _, err := r.Audit(ctx, owner.Token); err != nil {
			t.Fatal("failed resume lost management access")
		}
	}
	if _, err := r.db.ExecContext(ctx, "DROP TRIGGER fail_resume; UPDATE owners SET handle = 'other' WHERE handle = 'sam'"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ResumeProfile(ctx); err == nil || got != nil {
		t.Fatal("rebound a profile with a changed handle")
	}
}

type testProfile struct {
	path   string
	marker [sha256.Size]byte
}

func (p testProfile) reopen(t *testing.T) *Registry {
	t.Helper()
	r, err := OpenProfile(p.path, p.marker)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func profileRegistry(t *testing.T) (*Registry, []Owner, testProfile) {
	t.Helper()
	r, owners, path := enrollmentRegistry(t)
	if err := r.InitializeProfile(t.Context()); err != nil {
		t.Fatal(err)
	}
	marker, err := r.ProfileDigest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return r, owners, testProfile{path, marker}
}

func TestFreshProfile(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	marker, err := r.ProfileDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range owners {
		account, err := r.Account(ctx, owner.Handle)
		if err != nil || account.ID != owner.ID || account.Handle != owner.Handle {
			t.Fatal("missing original owner")
		}
		agents, err := r.Agents(ctx, owner.Token)
		if err != nil || len(agents) != 0 {
			t.Fatal("new profile contains agents")
		}
		for _, name := range []string{"muse", "codex", "gemini", "deepseek", "scout"} {
			inv := mustInvite(t, r, owner, name)
			requireClaimDenied(t, r, inv)
			keys := clientKeys()
			client, err := r.ClaimClient(ctx, inv, "@"+owner.Handle+"/"+name, digests(keys))
			if err != nil || r.ApproveClient(ctx, owner.Token, client.ID, "kite") != nil {
				t.Fatalf("failed to enroll %s as a terminal", name)
			}
			checkAccess(t, r, keys.Send, "send", client)
		}
	}
	if got, err := r.ProfileDigest(ctx); err != nil || got != marker {
		t.Fatal("terminal enrollment changed the profile marker")
	}
}

func TestCannotInitializeSeededProfile(t *testing.T) {
	r, _, _, _ := muses(t)
	if err := r.InitializeProfile(t.Context()); err != ErrDenied {
		t.Fatal("created a profile with simulated agents")
	}
}

func TestProfileRejectsNonterminal(t *testing.T) {
	ctx := t.Context()
	r, owners, profile := profileRegistry(t)
	if _, err := r.db.Exec("INSERT INTO agents VALUES ('cli_short', ?, 'writer', 'pending')", owners[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Approve(ctx, owners[0].Token, "cli_short"); err != ErrDenied {
		t.Fatal("approved a simulated agent in a profile")
	}
	if got, err := r.ResumeProfile(ctx); err != ErrDenied || got != nil {
		t.Fatal("rebound a profile containing a nonterminal")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := OpenProfile(profile.path, profile.marker); err == nil || got != nil {
		t.Fatal("opened a profile containing a nonterminal")
	}
}

func TestProfileRequiresCurrentSchemaAndMarker(t *testing.T) {
	for name, damage := range map[string]string{
		"v0":              "PRAGMA user_version = 0",
		"v1":              "PRAGMA user_version = 1",
		"v2":              "PRAGMA user_version = 2",
		"v3":              "PRAGMA user_version = 3",
		"v4":              "PRAGMA user_version = 4",
		"v5":              "PRAGMA user_version = 5",
		"v6":              "PRAGMA user_version = 6",
		"v7":              "PRAGMA user_version = 7",
		"v8":              "PRAGMA user_version = 8",
		"v9":              "PRAGMA user_version = 9",
		"v10":             "PRAGMA user_version = 10",
		"v11":             "PRAGMA user_version = 11",
		"v12":             "PRAGMA user_version = 12",
		"v13":             "PRAGMA user_version = 13",
		"future":          "PRAGMA user_version = 15",
		"wrong marker":    "",
		"missing limits":  "DELETE FROM automation_limits",
		"wrong handle":    "UPDATE owners SET handle = 'other' WHERE handle = 'sam'",
		"missing account": "DELETE FROM owner_accounts WHERE handle = 'alex'",
		"extra owner":     "INSERT INTO owners VALUES ('extra', 'extra', zeroblob(32))",
		"replacement owner": `BEGIN;
			PRAGMA defer_foreign_keys = ON;
			UPDATE owners SET id = 'replacement' WHERE handle = 'sam';
			UPDATE owner_accounts SET owner_id = 'replacement' WHERE handle = 'sam';
          UPDATE automation_limits SET owner_id='replacement' WHERE owner_id NOT IN (SELECT id FROM owners);
			UPDATE audit_events SET owner_id = 'replacement' WHERE owner_id NOT IN (SELECT id FROM owners);
			COMMIT;`,
	} {
		t.Run(name, func(t *testing.T) {
			r, _, profile := profileRegistry(t)
			if name == "wrong marker" {
				profile.marker[0] ^= 1
			} else if _, err := r.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(profile.path)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := OpenProfile(profile.path, profile.marker); err != errStore || got != nil {
				t.Fatal("opened an incompatible profile")
			}
			if after, err := os.ReadFile(profile.path); err != nil || !bytes.Equal(before, after) {
				t.Fatal("modified an incompatible profile")
			}
		})
	}
}

func TestMarkedRegistryRequiresDirectoryMarker(t *testing.T) {
	r, _, profile := profileRegistry(t)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := Open(profile.path); err != errStore || got != nil {
		if got != nil {
			got.Close()
		}
		t.Fatal("opened marked registry without a directory marker")
	}
}
