package identity

import (
	"strings"
	"testing"
)

const firstNote = "  안녕 🌱\n<hello>  "

func muses(t *testing.T) (*Registry, enrollment, enrollment, string) {
	t.Helper()
	r, owners, path := enrollmentRegistry(t)
	return r, enrollMuse(t, r, owners[0], true), enrollMuse(t, r, owners[1], true), path
}

func request(t *testing.T, r *Registry, a, b enrollment, key string) string {
	t.Helper()
	id, err := r.RequestPair(t.Context(), a.Owner.Token, a.Keys.Send, b.Agent.ID, key, firstNote)
	if err != nil || id == "" {
		t.Fatal("request failed", err)
	}
	return id
}

func checkView(t *testing.T, r *Registry, a, b enrollment, id, state, note string, count int) Thread {
	t.Helper()
	v, err := r.Conversation(t.Context(), a.Owner.Token, a.Agent.ID, b.Agent.ID)
	if err != nil || v.ID != id || v.State != state || v.Note != note || len(v.Messages) != count {
		t.Fatalf("expected %s with %d messages, got %s with %d (%v)", state, count, v.State, len(v.Messages), err)
	}
	return v
}

func TestPairConsent(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	checkView(t, r, a, b, "", "idle", "", 0)
	for _, bad := range [][3]string{
		{b.Owner.Token, a.Keys.Send, b.Agent.ID}, {a.Keys.Read, a.Keys.Send, b.Agent.ID},
		{a.Owner.Token, a.Keys.Read, b.Agent.ID}, {a.Owner.Token, a.Keys.Send, a.Agent.ID},
		{a.Owner.Token, a.Keys.Send, "unknown"},
	} {
		if id, err := r.RequestPair(ctx, bad[0], bad[1], bad[2], "start", firstNote); err != ErrDenied || id != "" {
			t.Fatal("invalid request accepted")
		}
	}
	id := request(t, r, a, b, "start")
	checkView(t, r, a, b, id, "outgoing", firstNote, 0)
	checkView(t, r, b, a, id, "incoming", firstNote, 0)
	if v, err := r.Conversation(ctx, b.Owner.Token, a.Agent.ID, b.Agent.ID); err != ErrDenied || v.Note != "" || v.ID != "" {
		t.Fatal("owner could inspect a different agent")
	}
	for _, e := range []enrollment{a, b} {
		if got, err := r.Incoming(ctx, e.Keys.Read, id); err != ErrDenied || got != nil {
			t.Fatal("agent saw pending request")
		}
		if _, err := r.SendDirect(ctx, e.Keys.Send, id, "early", "early", ""); err != ErrDenied {
			t.Fatal("sent before consent")
		}
	}
	for _, bad := range [][2]string{
		{a.Owner.Token, "accept"}, {a.Owner.Token, "decline"}, {b.Owner.Token, "withdraw"},
		{b.Owner.Token, "disconnect"}, {b.Keys.Send, "accept"}, {b.Owner.Token, "unknown"},
	} {
		if r.DecidePair(ctx, bad[0], id, bad[1]) != ErrDenied {
			t.Fatal("allowed invalid decision")
		}
	}
	if request(t, r, a, b, "start") != id {
		t.Fatal("retry created a second request")
	}
	if _, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, b.Agent.ID, "start", "changed"); err != ErrDenied {
		t.Fatal("changed note accepted")
	}
	if _, err := r.RequestPair(ctx, b.Owner.Token, b.Keys.Send, a.Agent.ID, "other", firstNote); err != ErrDenied {
		t.Fatal("reverse request accepted")
	}
	if r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "read") != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("owner review requires an agent read key")
	}
	if r.DecidePair(ctx, b.Owner.Token, id, "accept") != ErrDenied || request(t, r, a, b, "start") != id {
		t.Fatal("decision replay or request retry failed")
	}
	v := checkView(t, r, b, a, id, "active", "", 1)
	first := v.Messages[0]
	if first.ID == "" || first.ID == id || first.SenderID != a.Agent.ID || first.Body != firstNote || first.At != r.now() || first.ReplyTo != "" {
		t.Fatal("incorrect first message")
	}
	if got, err := r.Incoming(ctx, b.Keys.Read, id); err != ErrDenied || got != nil {
		t.Fatal("revoked key worked")
	}
	read, err := r.Rotate(ctx, b.Owner.Token, b.Agent.ID, "read")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got, err := r.Incoming(ctx, read, id); err != nil || len(got) != 1 || got[0] != first {
			t.Fatal("release was not stable")
		}
	}
}

func checkPairEvents(t *testing.T, r *Registry, e enrollment, want ...string) {
	t.Helper()
	events, err := r.Audit(t.Context(), e.Owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range events {
		if !strings.HasPrefix(ev.Kind, "pair_") && !strings.HasPrefix(ev.Kind, "message_") {
			continue
		}
		if n >= len(want) || ev.Kind != want[n] || ev.AgentID != e.Agent.ID || ev.Name != "muse" || ev.Scope != "" {
			t.Fatal("unexpected event, duplicated event, or private data in audit")
		}
		n++
	}
	if n != len(want) {
		t.Fatal("missing owner event")
	}
}

func TestPairRaceAndReopen(t *testing.T) {
	ctx := t.Context()
	r, a, b, path := muses(t)
	other := openTestRegistry(t, path)
	stores := [2]*Registry{r, other}
	type result struct {
		id       string
		err      error
		from, to enrollment
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for i, from := range []enrollment{a, b} {
		to := []enrollment{b, a}[i]
		go func() {
			<-start
			id, err := stores[i].RequestPair(ctx, from.Owner.Token, from.Keys.Send, to.Agent.ID, "start", firstNote)
			results <- result{id, err, from, to}
		}()
	}
	close(start)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	if win.err != nil || win.id == "" || lose.err != ErrDenied || lose.id != "" {
		t.Fatal("expected one open request")
	}
	start = make(chan struct{})
	decisions := make(chan error, 2)
	for _, store := range stores {
		go func() {
			<-start
			decisions <- store.DecidePair(ctx, win.to.Owner.Token, win.id, "accept")
		}()
	}
	close(start)
	x, y := <-decisions, <-decisions
	if !(x == nil && y == ErrDenied || x == ErrDenied && y == nil) {
		t.Fatal("expected one committed decision")
	}
	first := checkView(t, r, win.from, win.to, win.id, "active", "", 1).Messages[0]
	if r.Close() != nil || other.Close() != nil {
		t.Fatal("close")
	}
	r = openTestRegistry(t, path)
	if got, err := r.Incoming(ctx, win.to.Keys.Read, win.id); err != nil || len(got) != 1 || got[0] != first {
		t.Fatal("reopen lost release")
	}
	if request(t, r, win.from, win.to, "start") != win.id {
		t.Fatal("retry changed after reopen")
	}
	checkPairEvents(t, r, win.from, "pair_requested", "pair_accepted")
	checkPairEvents(t, r, win.to, "pair_received", "pair_accepted")
}

func TestPairRevokeDuringReview(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	id := request(t, r, a, b, "start")
	if r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send") != nil {
		t.Fatal("revoke")
	}
	checkView(t, r, a, b, "", "idle", "", 0)
	checkView(t, r, b, a, "", "idle", "", 0)
	var err error
	a.Keys.Send, err = r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send")
	if err != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != ErrDenied {
		t.Fatal("restored obsolete request")
	}
	if _, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, b.Agent.ID, "start", firstNote); err != ErrDenied {
		t.Fatal("obsolete key retried")
	}
	fresh := request(t, r, a, b, "fresh")
	if _, err := r.Rotate(ctx, a.Owner.Token, a.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	if r.Revoke(ctx, b.Owner.Token, b.Agent.ID, "send") != nil || r.DecidePair(ctx, b.Owner.Token, fresh, "accept") != nil {
		t.Fatal("unrelated revocation or rotation broke review")
	}
	checkPairEvents(t, r, a, "pair_requested", "pair_withdrawn", "pair_requested", "pair_accepted")
	checkPairEvents(t, r, b, "pair_received", "pair_withdrawn", "pair_received", "pair_accepted")
}

func TestPairClosure(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	for _, tc := range []struct{ decision, token string }{{"decline", b.Owner.Token}, {"withdraw", a.Owner.Token}} {
		id := request(t, r, a, b, tc.decision)
		if r.DecidePair(ctx, tc.token, id, tc.decision) != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != ErrDenied {
			t.Fatal("pending closure failed")
		}
		checkView(t, r, a, b, "", "idle", "", 0)
		checkView(t, r, b, a, "", "idle", "", 0)
	}
	id := request(t, r, a, b, "disable")
	if r.Disable(ctx, b.Owner.Token, b.Agent.ID) != nil || r.DecidePair(ctx, b.Owner.Token, id, "accept") != ErrDenied {
		t.Fatal("disable failed")
	}
	checkView(t, r, a, b, "", "unavailable", "", 0)
	checkView(t, r, b, a, "", "unavailable", "", 0)
	if _, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, b.Agent.ID, "again", firstNote); err != ErrDenied {
		t.Fatal("requested disabled peer")
	}
	checkPairEvents(t, r, a, "pair_requested", "pair_declined", "pair_requested", "pair_withdrawn", "pair_requested", "pair_disconnected")
	checkPairEvents(t, r, b, "pair_received", "pair_declined", "pair_received", "pair_withdrawn", "pair_received", "pair_disconnected")
}

func TestPairRollback(t *testing.T) {
	ctx := t.Context()
	r, a, b, _ := muses(t)
	fail := func() {
		t.Helper()
		_, err := r.db.ExecContext(ctx, `CREATE TRIGGER fail_peer BEFORE INSERT ON audit_events
			WHEN NEW.owner_id=(SELECT id FROM owners WHERE handle='sam')
			BEGIN SELECT RAISE(ABORT, 'private detail'); END`)
		if err != nil {
			t.Fatal(err)
		}
	}
	restore := func() {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, "DROP TRIGGER fail_peer"); err != nil {
			t.Fatal(err)
		}
	}
	fail()
	if id, err := r.RequestPair(ctx, a.Owner.Token, a.Keys.Send, b.Agent.ID, "start", firstNote); err != errStore || id != "" {
		t.Fatal("failed request leaked data")
	}
	checkView(t, r, b, a, "", "idle", "", 0)
	restore()
	id := request(t, r, a, b, "start")
	fail()
	if r.DecidePair(ctx, b.Owner.Token, id, "accept") != errStore || r.Revoke(ctx, a.Owner.Token, a.Agent.ID, "send") != errStore || r.Disable(ctx, a.Owner.Token, a.Agent.ID) != errStore {
		t.Fatal("failed transition not rolled back")
	}
	checkView(t, r, a, b, id, "outgoing", firstNote, 0)
	checkAccess(t, r, a.Keys.Send, "send", a.Agent)
	restore()
	if r.DecidePair(ctx, b.Owner.Token, id, "accept") != nil {
		t.Fatal("accept")
	}
	fail()
	if msg, err := r.SendDirect(ctx, a.Keys.Send, id, "next", "extra", ""); err != errStore || msg != "" {
		t.Fatal("failed message leaked data")
	}
	checkView(t, r, b, a, id, "active", "", 1)
	checkPairEvents(t, r, a, "pair_requested", "pair_accepted")
	checkPairEvents(t, r, b, "pair_received", "pair_accepted")
}
