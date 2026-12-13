package identity

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func reservation(t *testing.T, r *Registry, from, to enrollment, thread, key string) Approval {
	t.Helper()
	a := Approval{
		ThreadID: thread, From: from.Agent.Address, Executor: to.Agent.Address,
		Venue: "juniper", Slot: r.now().UTC().Add(4 * 24 * time.Hour).Truncate(time.Minute).Format(time.RFC3339),
		Deadline: r.now().UTC().Add(3 * 24 * time.Hour).Format(time.RFC3339), Project: "kite",
	}
	var err error
	a.TaskID, err = r.RequestApproval(t.Context(), from.Keys.Send, thread, key, a.Venue, a.Slot, a.Deadline)
	if err != nil || a.TaskID == "" {
		t.Fatal("missing proposal", err)
	}
	return a
}

func checkApprovals(t *testing.T, r *Registry, owner Owner, want ...Approval) {
	t.Helper()
	got, err := r.OwnerApprovals(t.Context(), owner.Token)
	if err != nil || got == nil || !slices.Equal(got, want) {
		t.Fatalf("owner approvals = %+v, %v, want %+v", got, err, want)
	}
}

func denyExecution(t *testing.T, r *Registry, token, key string, a Approval) {
	t.Helper()
	id, err := r.ExecuteApproval(t.Context(), token, a.ThreadID, a.TaskID, key, a.Venue, a.Slot)
	if err != ErrDenied || id != "" {
		t.Fatalf("unexpected execution or retry %q, %v", id, err)
	}
}

func TestApprovalLifecycle(t *testing.T) {
	ctx := t.Context()
	r, b, a, c, profile := groupClients(t)
	thread := allowTasks(t, r, b, a, "open") // The initiator can also be the reviewer.
	p := reservation(t, r, a, b, thread, "proposal")
	checkApprovals(t, r, a.Owner)
	check := func(state, status, latest, actor, action string) {
		t.Helper()
		p.Status = status
		want := Task{ID: p.TaskID, From: p.From, Deadline: p.Deadline, State: state, Latest: latest, Approval: status}
		for _, client := range []enrollment{a, b} {
			list, err := r.ClientTasks(ctx, client.Keys.Read, thread)
			if err != nil || !list.Enabled || !slices.Equal(list.Items, []Task{want}) {
				t.Fatal("agent tasks", list, err)
			}
			var inbox []TaskInboxItem
			if action != "" {
				inbox = []TaskInboxItem{{ThreadID: thread, ID: p.TaskID, From: p.From, NextActor: actor,
					NextAction: action, State: state, Deadline: p.Deadline, Latest: latest, Approval: status}}
			}
			checkTaskInbox(t, r, client, "", inbox, "", 0)
		}
		owner := ownerTasks(t, r, a.Owner, thread)
		want.Approval = ""
		if owner == nil || !slices.Equal(owner.Items, []Task{want}) {
			t.Fatal("dashboard task projection changed")
		}
		if status != "review" {
			checkApprovals(t, r, a.Owner, p)
		}
	}
	check("requested", "review", p.TaskID, p.Executor, "decide")
	message, err := r.ClientRead(ctx, b.Keys.Read, thread, p.TaskID)
	if err != nil || message.Body != "Simulated reservation for two at juniper on "+p.Slot+"." || message.ReplyTo != "" {
		t.Fatal("canonical proposal", message, err)
	}
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != ErrDenied {
		t.Fatal("decision before peer review")
	}
	if id, err := r.RequestApproval(ctx, a.Keys.Send, thread, "proposal", p.Venue, p.Slot, p.Deadline); err != nil || id != p.TaskID {
		t.Fatal("proposal retry", err)
	}
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "proposal", p.Deadline, message.Body); err != ErrDenied {
		t.Fatal("proposal retried as regular task")
	}
	if _, err := r.RequestApproval(ctx, a.Keys.Send, thread, "proposal", "willow", p.Slot, p.Deadline); err != ErrDenied {
		t.Fatal("changed target on retry")
	}
	denyTask(t, r, a.Keys.Send, thread, p.TaskID, "wrong", "accept", "")
	accepted := updateTask(t, r, b, thread, p.TaskID, "yes", "accept", "")
	check("accepted", "pending", accepted, "@"+a.Owner.Handle, "approve")
	denyExecution(t, r, b.Keys.Send, "go", p)
	for _, token := range []string{a.Keys.Send, b.Keys.Read, b.Keys.Listen} {
		if rows, err := r.OwnerApprovals(ctx, token); err != ErrDenied || rows != nil {
			t.Fatal("agent listed owner decisions")
		}
		if err := r.DecideApproval(ctx, token, thread, p.TaskID, "approve"); err != ErrDenied {
			t.Fatal("agent approved a proposal")
		}
	}
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != nil {
		t.Fatal(err)
	}
	check("accepted", "approved", accepted, p.Executor, "execute")
	if v := expectReview(t, r, b, a, thread, "active"); len(v.Messages) != 3 {
		t.Fatal("owner decision posted a message")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	check("accepted", "approved", accepted, p.Executor, "execute")
	for _, token := range []string{a.Owner.Token, a.Keys.Send, b.Keys.Read, b.Keys.Listen, c.Keys.Send} {
		denyExecution(t, r, token, "go", p)
	}
	changed := p
	changed.Venue = "willow"
	denyExecution(t, r, b.Keys.Send, "go", changed)
	later := p
	later.Slot = r.now().UTC().Add(6 * 24 * time.Hour).Truncate(time.Minute).Format(time.RFC3339)
	denyExecution(t, r, b.Keys.Send, "go", later)
	for _, action := range []string{"complete", "fail"} {
		denyTask(t, r, b.Keys.Send, thread, p.TaskID, "go", action, "Done")
	}
	final, err := r.ExecuteApproval(ctx, b.Keys.Send, thread, p.TaskID, "go", p.Venue, p.Slot)
	if err != nil || final == "" {
		t.Fatal("execute", err)
	}
	check("completed", "used", final, "", "")
	receipt, err := r.ClientRead(ctx, a.Keys.Read, thread, final)
	if err != nil || receipt.Body != "Simulated reservation for two recorded. No real booking was made." || receipt.ReplyTo != p.TaskID {
		t.Fatal("receipt", receipt, err)
	}
	denyTask(t, r, b.Keys.Send, thread, p.TaskID, "go", "complete", receipt.Body)
	denyTask(t, r, a.Keys.Send, thread, p.TaskID, "stop", "cancel", "")
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "go", receipt.Body, p.TaskID); err != ErrDenied {
		t.Fatal("retried receipt as chat")
	}
	denyExecution(t, r, b.Keys.Send, "go", changed)
	denyExecution(t, r, b.Keys.Send, "go", later)
	denyExecution(t, r, b.Keys.Send, "again", p)
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "withdraw"); err != ErrDenied {
		t.Fatal("withdrew used proposal")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if id, err := r.ExecuteApproval(ctx, b.Keys.Send, thread, p.TaskID, "go", p.Venue, p.Slot); err != nil || id != final {
		t.Fatal("lost receipt retry", err)
	}
	if v := expectReview(t, r, b, a, thread, "active"); len(v.Messages) != 4 {
		t.Fatal("unexpected deliveries")
	}
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil || events[len(events)-2].Kind != "action_approved" {
		t.Fatal("missing decision event", err)
	}
	counts, err := r.InboxCounts(ctx, a.Keys.Read)
	if err != nil || counts.Direct != 3 {
		t.Fatal("implicit acknowledgement", counts, err)
	}
	signal, err := r.InboxSignal(ctx, a.Keys.Listen)
	if err != nil || !signal.Pending {
		t.Fatal("missing signal", err)
	}
	public, err := json.Marshal([]any{events, counts, signal, ownerTasks(t, r, a.Owner, thread)})
	if err != nil || strings.Contains(string(public), p.Venue) || strings.Contains(string(public), p.Slot) {
		t.Fatal("leaked reservation details")
	}
}

func TestApprovalScope(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	a := projectClient(t, r, owners[0], "writer", "kite")
	b := projectClient(t, r, owners[0], "reader", "kite")
	c := projectClient(t, r, owners[0], "other", "kite")
	x, y := approvedClient(t, r, owners[0], "x"), approvedClient(t, r, owners[1], "y")
	thread := allowTasks(t, r, a, b, "ab")
	other := allowTasks(t, r, b, c, "bc")
	p := reservation(t, r, a, b, thread, "first")
	deny := func(token, target, key, venue, slot, due string) {
		t.Helper()
		if id, err := r.RequestApproval(ctx, token, target, key, venue, slot, due); err != ErrDenied || id != "" {
			t.Fatal("unexpected proposal", err)
		}
	}
	for _, token := range []string{a.Keys.Read, a.Keys.Listen, a.Owner.Token, c.Keys.Send} {
		deny(token, thread, "key", p.Venue, p.Slot, p.Deadline)
	}
	deny(a.Keys.Send, shareThread(t, r, a, c, "ac"), "key", p.Venue, p.Slot, p.Deadline)
	deny(x.Keys.Send, shareThread(t, r, x, y, "xy"), "key", p.Venue, p.Slot, p.Deadline)
	deny(a.Keys.Send, activeGroup(t, r, a, b).GroupID, "key", p.Venue, p.Slot, p.Deadline)
	deny(b.Keys.Send, other, "nested", p.Venue, p.Slot, p.Deadline)
	deny(a.Keys.Send, thread, "key", "Juniper", p.Slot, p.Deadline)
	deny(a.Keys.Send, thread, "key", p.Venue, p.Slot, p.Slot)
	deny(a.Keys.Send, thread, "key", p.Venue, p.Slot, r.now().UTC().Format(time.RFC3339))
	deny(a.Keys.Send, thread, "key", p.Venue, p.Slot[:17]+"01Z", p.Deadline)
	updateTask(t, r, b, thread, p.TaskID, "yes", "accept", "")
	checkApprovals(t, r, owners[1])
	if r.DecideApproval(ctx, owners[1].Token, thread, p.TaskID, "approve") != ErrDenied ||
		r.DecideApproval(ctx, owners[0].Token, other, p.TaskID, "approve") != ErrDenied {
		t.Fatal("wrong owner or thread")
	}
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != nil {
		t.Fatal(err)
	}
	wrong := p
	wrong.ThreadID = other
	denyExecution(t, r, b.Keys.Send, "go", wrong)
	original, err := r.ClientRead(ctx, b.Keys.Read, thread, p.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := r.RequestTask(ctx, a.Keys.Send, thread, "ordinary", p.Deadline, original.Body)
	if err != nil {
		t.Fatal(err)
	}
	deny(a.Keys.Send, thread, "ordinary", p.Venue, p.Slot, p.Deadline)
	updateTask(t, r, b, thread, ordinary, "ok", "accept", "")
	if r.DecideApproval(ctx, a.Owner.Token, thread, ordinary, "approve") != ErrDenied {
		t.Fatal("approved plain text")
	}
	wrong = p
	wrong.TaskID = ordinary
	denyExecution(t, r, b.Keys.Send, "go", wrong)
	updateTask(t, r, b, thread, ordinary, "go", "complete", "Simulated reservation for two recorded. No real booking was made.")
	denyExecution(t, r, b.Keys.Send, "go", wrong)
}

func TestApprovalStop(t *testing.T) {
	for _, reason := range []string{"refuse", "withdraw", "decline", "cancel", "optout", "requester", "executor", "pause", "deadline", "retention"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, _, profile := groupClients(t)
			now := r.now().UTC().Truncate(time.Second)
			r.now = func() time.Time { return now }
			thread := allowTasks(t, r, a, b, "open")
			p := reservation(t, r, a, b, thread, "request")
			decide := func(action string) error { return r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, action) }
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			if reason == "decline" {
				updateTask(t, r, b, thread, p.TaskID, "decline", "decline", "")
			} else {
				updateTask(t, r, b, thread, p.TaskID, "accept", "accept", "")
				if decide("withdraw") != ErrDenied || decide("Approve") != ErrDenied {
					t.Fatal("invalid decision")
				}
				if reason != "refuse" {
					must(decide("approve"))
					if decide("approve") != ErrDenied || decide("refuse") != ErrDenied {
						t.Fatal("changed approval")
					}
				}
			}
			p.Status = "closed"
			switch reason {
			case "withdraw", "refuse":
				must(decide(reason))
				p.Status = reason + "d"
				if reason == "withdraw" {
					p.Status = "withdrawn"
				}
				events, err := r.Audit(ctx, a.Owner.Token)
				if err != nil || events[len(events)-1].Kind != "action_"+p.Status {
					t.Fatal("missing event", err)
				}
			case "cancel":
				updateTask(t, r, a, thread, p.TaskID, "cancel", "cancel", "")
			case "optout":
				must(r.SetDelegation(ctx, a.Owner.Token, thread, false))
				must(r.SetDelegation(ctx, a.Owner.Token, thread, true))
			case "requester", "executor":
				agent := &a
				if reason == "executor" {
					agent = &b
				}
				must(r.Revoke(ctx, a.Owner.Token, agent.Agent.ID, "send"))
				if _, err := r.RequestApproval(ctx, a.Keys.Send, thread, "new", p.Venue, p.Slot, p.Deadline); err != ErrDenied {
					t.Fatal("new action without both grants")
				}
				var err error
				agent.Keys.Send, err = r.Rotate(ctx, a.Owner.Token, agent.Agent.ID, "send")
				must(err)
			case "pause":
				must(r.SetProjectPaused(ctx, a.Owner.Token, "kite", true))
				must(r.SetProjectPaused(ctx, a.Owner.Token, "kite", false))
			case "deadline":
				now = now.Add(3 * 24 * time.Hour)
			case "retention":
				must(r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "7d"}))
				now = now.Add(24 * time.Hour)
			}
			denyExecution(t, r, b.Keys.Send, "go", p)
			check := func() {
				t.Helper()
				if decide("approve") != ErrDenied || decide("withdraw") != ErrDenied || decide("refuse") != ErrDenied {
					t.Fatal("reopened decision")
				}
				denyExecution(t, r, b.Keys.Send, "go", p)
				checkTaskInbox(t, r, b, "", nil, "", 0)
				if reason == "retention" || reason == "decline" {
					checkApprovals(t, r, a.Owner)
				} else {
					checkApprovals(t, r, a.Owner, p)
				}
				if reason == "retention" {
					var cleared bool
					if err := r.db.QueryRow("SELECT action_digest IS NULL FROM tasks WHERE id=?", p.TaskID).Scan(&cleared); err != nil || !cleared {
						t.Fatal("retained a target fingerprint", err)
					}
				}
			}
			check()
			must(r.Close())
			r = profile.reopen(t)
			check()
		})
	}
}

func TestApprovalConcurrentDecisionsAndExecution(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	r.db.SetMaxOpenConns(2)
	for i := range 3 {
		key := strconv.Itoa(i)
		p := reservation(t, r, a, b, thread, "request"+key)
		updateTask(t, r, b, thread, p.TaskID, "accept"+key, "accept", "")
		compete := func(n int, attempt func(int) error) {
			t.Helper()
			results := make(chan error, n)
			for j := range n {
				go func() { results <- attempt(j) }()
			}
			wins := 0
			for range n {
				if err := <-results; err == nil {
					wins++
				} else if err != ErrDenied {
					t.Error(err)
				}
			}
			if wins != 1 {
				t.Fatalf("got %d winners", wins)
			}
		}
		compete(4, func(int) error { return r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve") })
		compete(6, func(j int) error {
			if i == 1 && j%2 == 0 {
				return r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "withdraw")
			}
			if i == 2 && j%2 == 0 {
				_, err := r.UpdateTask(ctx, a.Keys.Send, thread, p.TaskID, key+strconv.Itoa(j), "cancel", "")
				return err
			}
			_, err := r.ExecuteApproval(ctx, b.Keys.Send, thread, p.TaskID, key+strconv.Itoa(j), p.Venue, p.Slot)
			return err
		})
	}
}

func TestApprovalIntegrity(t *testing.T) {
	for name, statement := range map[string]string{
		"proposal":      "UPDATE direct_messages SET body=replace(body,'juniper','willow')",
		"deadline":      "UPDATE tasks SET deadline_ns = deadline_ns + 1000000000",
		"key":           "UPDATE direct_messages SET request_key='other' WHERE request_key='request'",
		"decision":      "UPDATE audit_events SET kind='action_refused' WHERE kind='action_approved'",
		"evidence":      "UPDATE audit_events SET scope='other' WHERE kind='action_approved'",
		"executor":      "UPDATE agents SET name='rewritten' WHERE name='reader'",
		"revived":       "UPDATE tasks SET state='accepted'",
		"request time":  "UPDATE direct_messages SET at_ns = at_ns + 7200000000000 WHERE request_key='request'",
		"review time":   "UPDATE direct_messages SET at_ns = at_ns + 1000000000 WHERE request_key='yes'",
		"review author": "UPDATE direct_messages SET sender_id=(SELECT sender_id FROM direct_messages WHERE request_key='request') WHERE request_key='yes'",
		"review link":   "UPDATE direct_messages SET reply_to='wrong' WHERE request_key='yes'",
		"review erased": "UPDATE direct_messages SET body='',reply_to='' WHERE request_key='yes'",
		"review body":   "UPDATE direct_messages SET body='Not accepted.' WHERE request_key='yes'",
		"receipt time":  "UPDATE direct_messages SET at_ns = at_ns + 1000000000 WHERE request_key='go'",
		"review key":    "UPDATE direct_messages SET request_key='other' WHERE request_key='yes'",
		"receipt key":   "UPDATE direct_messages SET request_key='other' WHERE request_key='go'",
		"promotion":     "UPDATE tasks SET decision='approved'",
		"grant":         "DELETE FROM credentials WHERE scope='send'",
		"receipt":       "UPDATE direct_messages SET body='Done' WHERE request_key='go'",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, a, b, _, profile := groupClients(t)
			thread := allowTasks(t, r, a, b, "open")
			// Retiming the request from 25 to 23 hours old must not extend its retention.
			now := r.now()
			clock := now
			r.now = func() time.Time { return clock }
			if name == "request time" {
				if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "7d"}); err != nil {
					t.Fatal(err)
				}
				clock = now.Add(-25 * time.Hour)
			}
			p := reservation(t, r, a, b, thread, "request")
			if name == "request time" {
				clock = now.Add(-2 * time.Hour)
			}
			updateTask(t, r, b, thread, p.TaskID, "yes", "accept", "")
			if name != "promotion" {
				if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != nil {
					t.Fatal(err)
				}
			}
			if name == "revived" {
				if err := r.SetDelegation(ctx, a.Owner.Token, thread, false); err != nil {
					t.Fatal(err)
				}
				if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(name, "receipt") {
				if _, err := r.ExecuteApproval(ctx, b.Keys.Send, thread, p.TaskID, "go", p.Venue, p.Slot); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := r.db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			clock = now
			denyExecution(t, r, b.Keys.Send, "go", p)
			if name == "receipt key" {
				denyExecution(t, r, b.Keys.Send, "other", p)
			}
			if name == "proposal" {
				p.Venue = "willow"
				denyExecution(t, r, b.Keys.Send, "go", p)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := OpenProfile(profile.path, profile.marker); err == nil {
				reopened.Close()
				t.Fatal("reopened damaged approval")
			}
		})
	}
}

func TestApprovalReplyTombstones(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "7d"}); err != nil {
		t.Fatal(err)
	}
	now := r.now()
	r.now = func() time.Time { return now }
	p := reservation(t, r, a, b, thread, "request")
	now = now.Add(time.Hour)
	accepted := updateTask(t, r, b, thread, p.TaskID, "yes", "accept", "")
	if err := r.DecideApproval(ctx, a.Owner.Token, thread, p.TaskID, "approve"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	receipt, err := r.ExecuteApproval(ctx, b.Keys.Send, thread, p.TaskID, "go", p.Venue, p.Slot)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(23 * time.Hour)
	for _, expired := range []bool{false, true} {
		checkApprovals(t, r, a.Owner)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		r = profile.reopen(t)
		r.now = func() time.Time { return now }
		if _, err := r.ClientRead(ctx, a.Keys.Read, thread, accepted); err != ErrDenied {
			t.Fatal("review survived retention", err)
		}
		_, err := r.ClientRead(ctx, a.Keys.Read, thread, receipt)
		if expired && err != ErrDenied || !expired && err != nil {
			t.Fatal("unexpected receipt retention", err)
		}
		now = now.Add(time.Hour)
	}
}

func TestApprovalAcceptanceClockRollback(t *testing.T) {
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	requested := r.now()
	now := requested
	r.now = func() time.Time { return now }
	p := reservation(t, r, a, b, thread, "request")

	now = requested.Add(-time.Nanosecond)
	denyTask(t, r, b.Keys.Send, thread, p.TaskID, "yes", "accept", "")
	checkApprovals(t, r, a.Owner)

	now = requested
	accepted := updateTask(t, r, b, thread, p.TaskID, "yes", "accept", "")
	now = requested.Add(-time.Nanosecond)
	if got := updateTask(t, r, b, thread, p.TaskID, "yes", "accept", ""); got != accepted {
		t.Fatal("clock rollback changed an existing acceptance")
	}
}
