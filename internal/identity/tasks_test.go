package identity

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func ownerTasks(t *testing.T, r *Registry, owner Owner, thread string) *TaskList {
	t.Helper()
	views, err := r.ClientConversations(t.Context(), owner.Token)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range views {
		if view.Thread.ID == thread {
			return view.Delegation
		}
	}
	return nil
}

func TestTaskDelivery(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, profile := groupClients(t)
	thread := shareThread(t, r, a, b, "start")
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	if list, err := r.ClientTasks(ctx, b.Keys.Read, thread); err != nil || list.Enabled || list.Items == nil || len(list.Items) != 0 {
		t.Fatal("private thread should start with delegation disabled", err)
	}
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "request", deadline, "Review"); err != ErrDenied {
		t.Fatal("implicit task permission")
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != nil {
		t.Fatal(err)
	}
	id, err := r.RequestTask(ctx, a.Keys.Send, thread, "request", deadline, "Review")
	if err != nil || id == "" {
		t.Fatal("missing request", err)
	}
	want := Task{ID: id, From: a.Agent.Address, Deadline: deadline, State: "requested", Latest: id}
	check := func() {
		t.Helper()
		for _, reader := range []enrollment{a, b} {
			list, err := r.ClientTasks(ctx, reader.Keys.Read, thread)
			if err != nil || !list.Enabled || !slices.Equal(list.Items, []Task{want}) {
				t.Fatal("wrong terminal view", err)
			}
		}
		list := ownerTasks(t, r, a.Owner, thread)
		if list == nil || !list.Enabled || !slices.Equal(list.Items, []Task{want}) {
			t.Fatal("wrong owner view")
		}
	}
	check()
	if m, err := r.ClientRead(ctx, b.Keys.Read, thread, id); err != nil || m.Body != "Review" || m.ReplyTo != "" {
		t.Fatal("missing request delivery", err)
	}
	accepted, err := r.UpdateTask(ctx, b.Keys.Send, thread, id, "accept", "accept", "")
	if err != nil || accepted == "" {
		t.Fatal("missing acceptance", err)
	}
	want.State, want.Latest = "accepted", accepted
	check()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	check()
	result, err := r.UpdateTask(ctx, b.Keys.Send, thread, id, "report", "complete", "Done")
	if err != nil || result == "" {
		t.Fatal("missing result", err)
	}
	want.State, want.Latest = "completed", result
	check()
	if m, err := r.ClientRead(ctx, a.Keys.Read, thread, result); err != nil || m.Body != "Done" || m.ReplyTo != id {
		t.Fatal("missing result delivery", err)
	}
	for _, e := range []enrollment{a, b} {
		if counts, err := r.InboxCounts(ctx, e.Keys.Read); err != nil || counts.Direct != 2 {
			t.Fatal("actions changed pending deliveries", err)
		}
	}
}

func allowTasks(t *testing.T, r *Registry, a, b enrollment, key string) string {
	t.Helper()
	thread := shareThread(t, r, a, b, key)
	if err := r.SetDelegation(t.Context(), a.Owner.Token, thread, true); err != nil {
		t.Fatal(err)
	}
	return thread
}

func requestTask(t *testing.T, r *Registry, a enrollment, thread, key, deadline string) string {
	t.Helper()
	id, err := r.RequestTask(t.Context(), a.Keys.Send, thread, key, deadline, "Review")
	if err != nil || id == "" {
		t.Fatal("request failed", err)
	}
	return id
}

func updateTask(t *testing.T, r *Registry, a enrollment, thread, id, key, action, result string) string {
	t.Helper()
	message, err := r.UpdateTask(t.Context(), a.Keys.Send, thread, id, key, action, result)
	if err != nil || message == "" {
		t.Fatal("update failed", action, err)
	}
	return message
}

func denyTask(t *testing.T, r *Registry, key, thread, id, retry, action, result string) {
	t.Helper()
	if got, err := r.UpdateTask(t.Context(), key, thread, id, retry, action, result); err != ErrDenied || got != "" {
		t.Fatal("unauthorized action", action, err)
	}
}

func TestTaskAuthority(t *testing.T) {
	ctx := t.Context()
	r, owners, _ := profileRegistry(t)
	a := projectClient(t, r, owners[0], "requester", "kite")
	b := projectClient(t, r, owners[0], "helper", "kite")
	c := projectClient(t, r, owners[0], "other", "kite")
	x, y := approvedClient(t, r, owners[0], "x"), approvedClient(t, r, owners[0], "y")
	z := approvedClient(t, r, owners[1], "z")
	thread := startLink(t, r, a, b, "open")
	for _, id := range []string{thread, shareThread(t, r, x, y, "same"), shareThread(t, r, x, z, "cross"), activeGroup(t, r, a, b).GroupID} {
		if err := r.SetDelegation(ctx, a.Owner.Token, id, true); err != ErrDenied {
			t.Fatal("ineligible opt-in", err)
		}
		if ownerTasks(t, r, a.Owner, id) != nil {
			t.Fatal("ineligible owner view")
		}
		for _, key := range []string{a.Keys.Read, x.Keys.Read} {
			if list, err := r.ClientTasks(ctx, key, id); err != ErrDenied || list.Items != nil {
				t.Fatal("ineligible link listed", err)
			}
		}
	}
	if err := r.DecidePair(ctx, a.Owner.Token, thread, "allow"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{owners[1].Token, a.Keys.Send, a.Keys.Read} {
		if err := r.SetDelegation(ctx, key, thread, true); err != ErrDenied {
			t.Fatal("foreign owner opt-in", err)
		}
	}
	if ownerTasks(t, r, owners[1], thread) != nil {
		t.Fatal("owner leak")
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != nil || r.SetDelegation(ctx, a.Owner.Token, thread, true) != ErrDenied {
		t.Fatal("stale opt-in", err)
	}
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	for _, key := range []string{a.Owner.Token, a.Keys.Listen, a.Keys.Send, c.Keys.Read} {
		if list, err := r.ClientTasks(ctx, key, thread); err != ErrDenied || list.Items != nil {
			t.Fatal("wrong read scope or endpoint", err)
		}
	}
	for _, key := range []string{a.Owner.Token, a.Keys.Listen, a.Keys.Read, c.Keys.Send} {
		if id, err := r.RequestTask(ctx, key, thread, "work", deadline, "Review"); err != ErrDenied || id != "" {
			t.Fatal("wrong send scope or endpoint", err)
		}
	}
	other := allowTasks(t, r, b, c, "another")
	task := requestTask(t, r, a, thread, "work", deadline)
	if _, err := r.RequestTask(ctx, b.Keys.Send, other, "nested", deadline, "Review"); err != ErrDenied {
		t.Fatal("nested request")
	}
	denyTask(t, r, b.Keys.Send, other, task, "wrong", "accept", "")
	for _, key := range []string{b.Owner.Token, b.Keys.Listen, b.Keys.Read, c.Keys.Send, a.Keys.Send} {
		denyTask(t, r, key, thread, task, "wrong", "accept", "")
	}
	updateTask(t, r, b, thread, task, "accept", "accept", "")
	if _, err := r.RequestTask(ctx, b.Keys.Send, other, "nested", deadline, "Review"); err != ErrDenied {
		t.Fatal("delegated accepted work")
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, false); err != nil || r.SetDelegation(ctx, a.Owner.Token, thread, false) != ErrDenied {
		t.Fatal("stale opt-out", err)
	}
	if list, err := r.ClientTasks(ctx, b.Keys.Read, thread); err != nil || list.Enabled || len(list.Items) != 1 || list.Items[0].State != "stopped" {
		t.Fatal("did not stop work", err)
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "chat", "Hello", ""); err != nil {
		t.Fatal("stopped chat", err)
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != nil {
		t.Fatal(err)
	}
	denyTask(t, r, b.Keys.Send, thread, task, "accept", "accept", "")
	denyTask(t, r, b.Keys.Send, thread, task, "done", "complete", "Done")
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "work", deadline, "Review"); err != ErrDenied {
		t.Fatal("retried stopped work")
	}
	requestTask(t, r, b, other, "nested", deadline)
}

func TestTaskRetryAndRoles(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	now := time.Now().UTC().Truncate(time.Second)
	r.now = func() time.Time { return now }
	deadline := now.Add(7 * 24 * time.Hour).Format(time.RFC3339)
	for _, bad := range []string{"", now.Format(time.RFC3339), deadline[:19] + ".0Z", deadline[:19] + "+00:00", now.Add(7*24*time.Hour + time.Second).Format(time.RFC3339)} {
		if _, err := r.RequestTask(ctx, b.Keys.Send, thread, "work", bad, "Review"); err != ErrDenied {
			t.Fatal("invalid deadline")
		}
	}
	for _, action := range []string{"complete", "fail", "cancel", "decline", "cancel-accepted"} {
		key := action + "-request"
		task := requestTask(t, r, b, thread, key, deadline)
		if requestTask(t, r, b, thread, key, deadline) != task {
			t.Fatal("duplicate request")
		}
		if _, err := r.SendDirect(ctx, b.Keys.Send, thread, key, "Review", ""); err != ErrDenied {
			t.Fatal("task retried as note")
		}
		if _, err := r.RequestTask(ctx, b.Keys.Send, thread, key, deadline, "Changed"); err != ErrDenied {
			t.Fatal("changed request")
		}
		if _, err := r.RequestTask(ctx, b.Keys.Send, thread, key, now.Add(time.Hour).Format(time.RFC3339), "Review"); err != ErrDenied {
			t.Fatal("changed deadline")
		}
		denyTask(t, r, a.Keys.Send, thread, task, "wrong", "cancel", "")
		denyTask(t, r, b.Keys.Send, thread, task, "wrong", "decline", "")
		denyTask(t, r, a.Keys.Send, thread, task, "wrong", "complete", "Done")
		denyTask(t, r, a.Keys.Send, thread, task, "wrong", "accept", "extra")
		denyTask(t, r, a.Keys.Send, thread, task, "wrong", "request", "")
		actor, update, result := a, action, ""
		if action != "cancel" && action != "decline" {
			result = "Report"
			accept := updateTask(t, r, a, thread, task, action+"-accept", "accept", "")
			if updateTask(t, r, a, thread, task, action+"-accept", "accept", "") != accept {
				t.Fatal("duplicate acceptance")
			}
			denyTask(t, r, a.Keys.Send, thread, task, "wrong", "accept", "")
			denyTask(t, r, a.Keys.Send, thread, task, "wrong", "decline", "")
			denyTask(t, r, a.Keys.Send, thread, task, "wrong", "fail", "  ")
			denyTask(t, r, b.Keys.Send, thread, task, "wrong", "complete", "Done")
		}
		if action == "cancel" || action == "cancel-accepted" {
			actor, update, result = b, "cancel", ""
		}
		final := updateTask(t, r, actor, thread, task, action+"-end", update, result)
		if updateTask(t, r, actor, thread, task, action+"-end", update, result) != final {
			t.Fatal("duplicate final")
		}
		denyTask(t, r, actor.Keys.Send, thread, task, action+"-end", update, "Changed")
		denyTask(t, r, actor.Keys.Send, thread, task, "after", update, result)
		denyTask(t, r, b.Keys.Send, thread, task, "after", "cancel", "")
		if action == "complete" {
			denyTask(t, r, a.Keys.Send, thread, task, action+"-end", "fail", result)
			if _, err := r.SendDirect(ctx, a.Keys.Send, thread, action+"-end", result, task); err != ErrDenied {
				t.Fatal("result retried as reply")
			}
		}
	}
	list, err := r.ClientTasks(ctx, b.Keys.Read, thread)
	if err != nil || len(list.Items) != 5 {
		t.Fatal("lost tasks", err)
	}
	for i, state := range []string{"completed", "failed", "cancelled", "declined", "cancelled"} {
		if list.Items[i].State != state || list.Items[i].From != b.Agent.Address {
			t.Fatal("wrong order or role")
		}
	}
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "open", deadline, "Review"); err != ErrDenied {
		t.Fatal("reused start key")
	}
	denyStart(t, r, b.Keys.Send, "team", "complete-request", a.Agent.Address)
}

func TestTaskDeadlinesAndRetention(t *testing.T) {
	ctx := t.Context()
	r, a, b, c, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	other := allowTasks(t, r, b, c, "other")
	now := time.Now().UTC().Truncate(time.Second)
	r.now = func() time.Time { return now }
	due := now.Add(time.Hour)
	deadline := due.Format(time.RFC3339)
	task := requestTask(t, r, a, thread, "work", deadline)
	now = due.Add(-time.Nanosecond)
	accepted := updateTask(t, r, b, thread, task, "accept", "accept", "")
	now = due
	denyTask(t, r, b.Keys.Send, thread, task, "report", "complete", "Done")
	denyTask(t, r, b.Keys.Send, thread, task, "accept", "accept", "")
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "work", deadline, "Review"); err != ErrDenied {
		t.Fatal("late request retry")
	}
	// A denied first action must still commit the sweep.
	now = due.Add(-time.Second)
	list := ownerTasks(t, r, a.Owner, thread)
	if list == nil || len(list.Items) != 1 || list.Items[0].State != "expired" || list.Items[0].Latest != accepted {
		t.Fatal("lost task expiry")
	}
	events, err := r.Audit(ctx, a.Owner.Token)
	if err != nil || events[len(events)-1].Kind != "task_expired" || events[len(events)-1].AgentID != a.Agent.ID || events[len(events)-1].Scope != "reader" {
		t.Fatal("missing expiry audit", err)
	}
	if m, err := r.ClientRead(ctx, b.Keys.Read, thread, task); err != nil || m.Body != "Review" {
		t.Fatal("deadline erased message", err)
	}
	now = due.Add(time.Second)
	deadline = now.Add(72 * time.Hour).Format(time.RFC3339)
	live := requestTask(t, r, a, thread, "new", deadline)
	now = now.Add(12 * time.Hour)
	latest := updateTask(t, r, b, thread, live, "yes", "accept", "")
	now = now.Add(12 * time.Hour)
	if err := r.SetRetention(ctx, a.Owner.Token, Retention{"1d", "7d"}); err != nil {
		t.Fatal(err)
	}
	if list, err := r.ClientTasks(ctx, b.Keys.Read, thread); err != nil || !list.Enabled || len(list.Items) != 0 {
		t.Fatal("listed expired task", err)
	}
	denyTask(t, r, b.Keys.Send, thread, live, "done", "complete", "Done")
	denyTask(t, r, b.Keys.Send, thread, live, "yes", "accept", "")
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "new", deadline, "Review"); err != ErrDenied {
		t.Fatal("retention restored request")
	}
	if m, err := r.ClientRead(ctx, a.Keys.Read, thread, latest); err != nil || m.ReplyTo != live || m.Body == "" {
		t.Fatal("retention removed surviving reply", err)
	}
	if _, err := r.ClientRead(ctx, b.Keys.Read, thread, live); err != ErrDenied {
		t.Fatal("retention retained request")
	}
	requestTask(t, r, b, other, "released", deadline)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if list := ownerTasks(t, r, a.Owner, thread); list == nil || len(list.Items) != 0 {
		t.Fatal("restored expired request")
	}
}

func TestTaskCapacity(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	for i := range 43 {
		if _, err := r.SendDirect(ctx, a.Keys.Send, thread, strconv.Itoa(i), "note", ""); err != nil {
			t.Fatal(err)
		}
	}
	first := requestTask(t, r, a, thread, "first", deadline)
	second := requestTask(t, r, a, thread, "second", deadline)
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "third", deadline, "Review"); err != ErrDenied {
		t.Fatal("failed to reserve space")
	}
	full := func() {
		t.Helper()
		if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "ordinary", "note", ""); err != ErrDenied {
			t.Fatal("chat consumed reserved slot")
		}
		denyShare(t, r, b.Keys.Send, fileUpload(thread, "share", []byte("data")))
	}
	full()
	updateTask(t, r, b, thread, first, "accept", "accept", "")
	full()
	updateTask(t, r, b, thread, second, "decline", "decline", "")
	if _, err := r.SendDirect(ctx, b.Keys.Send, thread, "released", "note", ""); err != nil {
		t.Fatal("decline did not release unused reservation", err)
	}
	full()
	final := updateTask(t, r, b, thread, first, "last", "complete", "Done")
	full()
	if updateTask(t, r, b, thread, first, "last", "complete", "Done") != final {
		t.Fatal("full thread blocked exact retry")
	}
	if v := expectReview(t, r, a, b, thread, "active"); len(v.Messages) != 50 {
		t.Fatal("post cap")
	}
}

func TestTaskOptInCapacity(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := shareThread(t, r, a, b, "start")
	for i := range 46 {
		if _, err := r.SendDirect(ctx, a.Keys.Send, thread, strconv.Itoa(i), "note", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != nil {
		t.Fatal("missing last opportunity to enable delegation", err)
	}
	if _, err := r.SendDirect(ctx, a.Keys.Send, thread, "extra", "note", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, false); err != nil {
		t.Fatal("cannot stop delegation with 48 posts", err)
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, thread, true); err != ErrDenied {
		t.Fatal("enabled delegation without room for a result", err)
	}
}

func TestTaskConcurrentDecisions(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, _ := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	task := requestTask(t, r, a, thread, "request", deadline)
	type outcome struct {
		id  string
		err error
	}
	out := make(chan outcome, 8)
	for range 8 {
		go func() {
			id, err := r.UpdateTask(ctx, b.Keys.Send, thread, task, "accept", "accept", "")
			out <- outcome{id, err}
		}()
	}
	var accepted string
	for range 8 {
		got := <-out
		if got.err != nil || got.id == "" || (accepted != "" && accepted != got.id) {
			t.Fatal("non-identical retry", got.err)
		}
		accepted = got.id
	}
	for i := range 8 {
		go func() {
			agent, action, result := b, "complete", "Done"
			if i%2 == 0 {
				agent, action, result = a, "cancel", ""
			}
			id, err := r.UpdateTask(ctx, agent.Keys.Send, thread, task, strconv.Itoa(i), action, result)
			out <- outcome{id, err}
		}()
	}
	var final string
	for range 8 {
		got := <-out
		if got.err == ErrDenied && got.id == "" {
			continue
		}
		if final != "" || got.id == "" || got.err != nil {
			t.Fatal("competing final actions", got.err)
		}
		final = got.id
	}
	if view := expectReview(t, r, a, b, thread, "active"); final == "" || len(view.Messages) != 4 || view.Messages[3].ID != final {
		t.Fatal("wrong number of deliveries")
	}
}

func TestTaskRollbackAndReconnection(t *testing.T) {
	ctx := t.Context()
	r, a, b, _, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	deadline := r.now().Add(time.Hour).UTC().Format(time.RFC3339)
	for _, body := range []string{"", " ", strings.Repeat("é", 257), string([]byte{0xff})} {
		if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "ask", deadline, body); err != ErrDenied {
			t.Fatal("invalid task body")
		}
	}
	task := requestTask(t, r, a, thread, "ask", deadline)
	if _, err := r.db.Exec("CREATE TRIGGER fail_task BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT,'fail'); END"); err != nil {
		t.Fatal(err)
	}
	if id, err := r.UpdateTask(ctx, b.Keys.Send, thread, task, "yes", "accept", ""); err != errStore || id != "" {
		t.Fatal("unaudited action", err)
	}
	if _, err := r.db.Exec("DROP TRIGGER fail_task"); err != nil {
		t.Fatal(err)
	}
	if list := ownerTasks(t, r, a.Owner, thread); list.Items[0].State != "requested" {
		t.Fatal("partial update")
	}
	if v := expectReview(t, r, a, b, thread, "active"); len(v.Messages) != 2 {
		t.Fatal("partial delivery")
	}
	updateTask(t, r, b, thread, task, "yes", "accept", "")
	if err := r.Revoke(ctx, a.Owner.Token, b.Agent.ID, "send"); err != nil {
		t.Fatal(err)
	}
	denyTask(t, r, b.Keys.Send, thread, task, "yes", "accept", "")
	denyTask(t, r, b.Keys.Send, thread, task, "done", "complete", "Done")
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "kite", true); err != nil {
		t.Fatal(err)
	}
	if err := r.SetProjectPaused(ctx, a.Owner.Token, "kite", false); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if _, err := r.ClientTasks(ctx, a.Keys.Read, thread); err != ErrDenied {
		t.Fatal("old link visible")
	}
	if _, err := r.RequestTask(ctx, a.Keys.Send, thread, "ask", deadline, "Review"); err != ErrDenied {
		t.Fatal("old link retry")
	}
	newThread := shareThread(t, r, a, b, "again")
	if list := ownerTasks(t, r, a.Owner, newThread); list == nil || list.Enabled || len(list.Items) != 0 {
		t.Fatal("carried consent or history")
	}
	if err := r.SetDelegation(ctx, a.Owner.Token, newThread, true); err != nil {
		t.Fatal(err)
	}
	denyTask(t, r, a.Keys.Send, newThread, task, "stop", "cancel", "")
	if _, err := r.RequestTask(ctx, a.Keys.Send, newThread, "ask", deadline, "Review"); err != ErrDenied {
		t.Fatal("reused closed key")
	}
}

func TestTaskStartup(t *testing.T) {
	r, a, b, _, profile := groupClients(t)
	thread := allowTasks(t, r, a, b, "open")
	now := time.Now().Add(-time.Hour)
	r.now = func() time.Time { return now }
	id := requestTask(t, r, a, thread, "request", now.Add(time.Minute).UTC().Format(time.RFC3339))
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = profile.reopen(t)
	if list := ownerTasks(t, r, a.Owner, thread); list == nil || len(list.Items) != 1 || list.Items[0].State != "expired" || list.Items[0].Latest != id {
		t.Fatal("startup missed expired task")
	}
}

func TestTaskInvalidStorage(t *testing.T) {
	for name, statement := range map[string]string{
		"missing permission": "DELETE FROM task_permissions",
		"changed deadline":   "UPDATE tasks SET deadline_ns=1",
		"unrelated reply":    "UPDATE direct_messages SET body='regular reply' WHERE reply_to<>''",
		"wrong responder":    "UPDATE direct_messages SET sender_id=(SELECT sender_id FROM direct_messages WHERE first_note) WHERE reply_to<>''",
		"wrong target":       "UPDATE direct_messages SET reply_to=(SELECT id FROM direct_messages WHERE first_note) WHERE reply_to<>''",
		"wrong thread":       "UPDATE tasks SET accepted_id=(SELECT id FROM direct_messages WHERE body='other')",
	} {
		t.Run(name, func(t *testing.T) {
			r, a, b, c, profile := groupClients(t)
			thread := allowTasks(t, r, a, b, "open")
			other := allowTasks(t, r, a, c, "second")
			id := requestTask(t, r, a, thread, "request", r.now().Add(time.Hour).UTC().Format(time.RFC3339))
			updateTask(t, r, b, thread, id, "yes", "accept", "")
			if _, err := r.SendDirect(t.Context(), c.Keys.Send, other, "other", "other", ""); err != nil {
				t.Fatal(err)
			}
			if _, err := r.db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := OpenProfile(profile.path, profile.marker); err == nil {
				reopened.Close()
				t.Fatal("reopened inconsistent task state")
			}
		})
	}
}
