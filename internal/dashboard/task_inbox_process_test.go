//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// An acknowledged request still needs work. A live task page must not depend
// on mail counts, contact initiation order or which adapter reads it.
func TestMCPProcessTaskInbox(t *testing.T) {
	ctx, s, dir, enroll := prepareMCPProcess(t)
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	fern := enroll("jerome", "fern", "kite")
	a, b, c := nova.launch(t, ctx, ""), iris.launch(t, ctx, ""), fern.launch(t, ctx, "")
	decide := func(kind, thread string) {
		t.Helper()
		applyOwner(t, s.http.Handler.(handler).service, "jerome", Action{Kind: kind, ThreadID: thread}, nil)
	}
	contact := func(peer, key string) string {
		t.Helper()
		thread := a.call("start", mcpArgs{"peer": peer, "key": key, "body": "synthetic opening"}).ThreadID
		decide("allow", thread)
		decide("enableDelegation", thread)
		return thread
	}
	outgoing, incoming := contact(iris.address, "open-iris"), contact(fern.address, "open-fern")
	a.list("task-inbox", 0)

	// Thirteen outgoing requests followed by thirteen earlier incoming
	// requests force a second page and put the cursor on Iris's thread.
	due := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	request := func(host mcpHost, thread string, minute int) string {
		t.Helper()
		return host.call("task-request", mcpArgs{
			"threadId": thread, "key": "request-" + strconv.Itoa(minute), "body": "synthetic review",
			"deadline": due.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339),
		}).ID
	}
	var outgoingIDs, incomingIDs []string
	for i := range 13 {
		outgoingIDs = append(outgoingIDs, request(a, outgoing, i+13))
	}
	for i := range 13 {
		incomingIDs = append(incomingIDs, request(c, incoming, i))
	}
	page := a.call("task-inbox", nil)
	if len(page.Items) != 25 || page.Remaining != 1 || page.Next != outgoingIDs[11] {
		t.Fatal("expected a full first page in deadline order")
	}
	wantIDs := append(incomingIDs, outgoingIDs...)
	for i, item := range page.Items {
		id := wantIDs[i]
		thread, from, next := incoming, fern.address, nova.address
		if i >= len(incomingIDs) {
			thread, from, next = outgoing, nova.address, iris.address
		}
		if item.ID != id || item.Latest != id || item.ThreadID != thread || item.From != from || item.NextActor != next ||
			item.NextAction != "decide" || item.State != "requested" || item.Deadline != due.Add(time.Duration(i)*time.Minute).Format(time.RFC3339) {
			t.Fatalf("incorrect task at position %d", i)
		}
	}
	c.denied("task-inbox", mcpArgs{"after": page.Next})
	for _, m := range a.list("inbox", 13) {
		a.call("ack", mcpArgs{"threadId": incoming, "id": m.ID})
	}
	accepted := a.call("task-update", mcpArgs{"threadId": incoming, "taskId": incomingIDs[0], "key": "take", "action": "accept"}).ID
	s = restartMCPDashboard(t, s, dir, nova.port)
	if a.call("counts", nil).Direct != 0 {
		t.Fatal("unexpected unacknowledged mail")
	}
	compare := func(after string) mcpResult {
		t.Helper()
		args := []string{"task-inbox"}
		params := mcpArgs{}
		if after != "" {
			args = append(args, after)
			params = mcpArgs{"after": after}
		}
		got := a.call("task-inbox", params)
		raw := nova.transfer(t, ctx, "", args...)
		var cli mcpResult
		if strings.Contains(string(raw), "synthetic ") || json.Unmarshal(raw, &cli) != nil || !reflect.DeepEqual(cli, got) {
			t.Fatal("task page differs between adapters or disclosed a body")
		}
		return got
	}
	reopened := compare("")
	if len(reopened.Items) != 25 || reopened.Next != page.Next {
		t.Fatal("lost open tasks on restart")
	}
	first := reopened.Items[0]
	if first.ID != incomingIDs[0] || first.State != "accepted" || first.NextActor != nova.address || first.NextAction != "report" || first.Latest != accepted {
		t.Fatal("acknowledged task lost its next step")
	}

	// Finishing the cursor before requesting the next page is safe.
	for _, action := range []string{"accept", "complete"} {
		args := mcpArgs{"threadId": outgoing, "taskId": page.Next, "key": action, "action": action}
		if action == "complete" {
			args["result"] = "synthetic review result"
		}
		b.call("task-update", args)
	}
	next := compare(page.Next)
	if len(next.Items) != 1 || next.Items[0].ID != outgoingIDs[12] || next.Next != "" || next.Remaining != 0 {
		t.Fatal("wrong continuation after completing the cursor")
	}
	decide("disableDelegation", outgoing)
	a.denied("task-inbox", mcpArgs{"after": page.Next})
	nova.transfer(t, ctx, "denied", "task-inbox", page.Next)
	a.list("task-inbox", 13)
	decide("disconnect", incoming)
	a.list("task-inbox", 0)
	applyOwner(t, s.http.Handler.(handler).service, "jerome", Action{Kind: "revoke", AgentID: nova.id, Scope: "read"}, nil)
	a.denied("task-inbox", nil)
}
