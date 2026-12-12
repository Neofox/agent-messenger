package identity

import (
	"reflect"
	"slices"
	"testing"
)

func TestResumeProfile(t *testing.T) {
	for _, state := range []string{"pending", "active"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, path := muses(t)
			if err := r.InitializeProfile(ctx); err != nil {
				t.Fatal(err)
			}
			id := request(t, r, a, b, "start")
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
			reopened := openTestRegistry(t, path)
			reopened.now = r.now
			owners, err := reopened.ResumeProfile(ctx)
			if err != nil || len(owners) != 2 {
				t.Fatal("resume failed", err)
			}
			for i, e := range []enrollment{a, b} {
				o := owners[i]
				account, err := reopened.Account(ctx, o.Handle)
				if err != nil || o.Handle != e.Owner.Handle || o.MuseID != e.Agent.ID || account.ID != e.Owner.ID {
					t.Fatal("profile changed identity")
				}
				if _, err := reopened.Audit(ctx, e.Owner.Token); err != ErrDenied {
					t.Fatal("old management token still active")
				}
				if got, err := reopened.Audit(ctx, o.Token); err != nil || !slices.Equal(got, events[o.Handle]) {
					t.Fatal("resume changed activity")
				}
				checkAccess(t, reopened, e.Keys.Send, "send", Agent{})
				checkAccess(t, reopened, o.SendKey, "send", e.Agent)
				checkAccess(t, reopened, e.Keys.Read, "read", e.Agent)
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
	r, a, b, path := muses(t)
	if err := r.InitializeProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	if err := r.Disable(ctx, b.Owner.Token, b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openTestRegistry(t, path)
	owners, err := r.ResumeProfile(ctx)
	if err != nil || len(owners) != 2 {
		t.Fatal("resume failed", err)
	}
	for i, status := range []string{"active", "disabled"} {
		o := owners[i]
		got, err := r.Agents(ctx, o.Token)
		if err != nil || len(got) != 1 || got[0].Status != status || got[0].Send || o.SendKey != "" {
			t.Fatal("resume restored revoked or disabled grant")
		}
	}
}

func TestProfileFailsClosed(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := enrollmentRegistry(t)
	a := enrollMuse(t, r, owners[0], true)
	if r.InitializeProfile(ctx) == nil {
		t.Fatal("marked partial seeds")
	}
	b := enrollMuse(t, r, owners[1], true)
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
	for _, e := range []enrollment{a, b} {
		checkAccess(t, r, e.Keys.Send, "send", e.Agent)
		if _, err := r.Audit(ctx, e.Owner.Token); err != nil {
			t.Fatal("failed resume lost management access")
		}
	}
	if _, err := r.db.ExecContext(ctx, "DROP TRIGGER fail_resume; UPDATE agents SET name = 'other' WHERE id = ?", b.Agent.ID); err != nil {
		t.Fatal(err)
	}
	enrollMuse(t, r, b.Owner, true)
	if got, err := r.ResumeProfile(ctx); err == nil || got != nil {
		t.Fatal("rebound profile to a different Muse")
	}
}
