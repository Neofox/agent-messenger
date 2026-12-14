//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// One proposal crosses both adapters, the owner's decision and a restart.
// No amount of message text substitutes for either the review or consent.
func TestMCPProcessApprovals(t *testing.T) {
	ctx, s, dir, enroll := prepareMCPProcess(t)
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	fern := enroll("jerome", "fern", "kite")
	a, b := nova.launch(t, ctx, ""), iris.launch(t, ctx, "")
	thread := a.call("start", mcpArgs{"peer": iris.address, "key": "open", "body": "synthetic contact"}).ThreadID
	service := s.http.Handler.(handler).service
	for _, action := range []string{"allow", "enableDelegation"} {
		applyOwner(t, service, "jerome", Action{Kind: action, ThreadID: thread}, nil)
	}

	cli := func(profile mcpProfile, args ...string) mcpResult {
		t.Helper()
		var result mcpResult
		out := profile.transfer(t, ctx, "", args...)
		if json.Unmarshal(out, &result) != nil || strings.Contains(string(out), "juniper") {
			t.Fatal("invalid response or reservation details disclosed")
		}
		return result
	}
	due := time.Now().UTC().Truncate(time.Minute).Add(time.Hour)
	deadline, slot := due.Format(time.RFC3339), due.Add(time.Hour).Format(time.RFC3339)
	task := cli(nova, "approval-request", thread, "ask", "juniper", slot, deadline).ID
	proposal := mcpArgs{"threadId": thread, "key": "ask", "venue": "juniper", "slot": slot, "deadline": deadline}
	if task == "" || a.call("approval-request", proposal).ID != task {
		t.Fatal("proposal retry did not return the same request")
	}
	verify := func(status, actor, action string) {
		t.Helper()
		for _, host := range []mcpHost{a, b} {
			item := host.list("task-inbox", 1)[0]
			if item.ID != task || item.Approval != status || item.NextActor != actor || item.NextAction != action {
				t.Fatal("wrong next step", status)
			}
		}
		list := cli(iris, "tasks", thread)
		if len(list.Items) != 1 || list.Items[0].ID != task || list.Items[0].Approval != status {
			t.Fatal("task status disagrees with the inbox", status)
		}
	}
	verify("review", iris.address, "decide")
	request := b.call("read", mcpArgs{"threadId": thread, "id": task})
	if !strings.Contains(request.Body, slot) || !strings.Contains(request.Body, "juniper") {
		t.Fatal("incomplete review details")
	}
	decide := func(action string) error {
		h := s.http.Handler.(handler)
		return s.registry.DecideApproval(ctx, h.service.tokens["jerome"], thread, task, action)
	}
	if decide("approve") == nil {
		t.Fatal("owner bypassed peer review")
	}
	execute := mcpArgs{"threadId": thread, "taskId": task, "key": "execute", "venue": "juniper", "slot": slot}
	b.denied("approval-execute", execute)
	b.call("task-update", mcpArgs{"threadId": thread, "taskId": task, "key": "review", "action": "accept"})
	verify("pending", "@jerome", "approve")
	b.denied("approval-execute", execute)
	if err := decide("approve"); err != nil {
		t.Fatal(err)
	}
	s = restartMCPDashboard(t, s, dir, nova.port)
	verify("approved", iris.address, "execute")
	a.denied("approval-execute", execute)
	fern.transfer(t, ctx, "denied", "approval-execute", thread, task, "execute", "juniper", slot)
	iris.transfer(t, ctx, "denied", "approval-execute", thread, task, "execute", "willow", slot)
	b.denied("task-update", mcpArgs{"threadId": thread, "taskId": task, "key": "fake", "action": "complete", "result": "Done"})

	receipt := b.call("approval-execute", execute).ID
	if receipt == "" || cli(iris, "approval-execute", thread, task, "execute", "juniper", slot).ID != receipt {
		t.Fatal("execution retry lost the receipt")
	}
	execute["key"] = "again"
	b.denied("approval-execute", execute)
	a.list("task-inbox", 0)
	closed := a.call("tasks", mcpArgs{"threadId": thread})
	if len(closed.Items) != 1 || closed.Items[0].Approval != "used" || closed.Items[0].Latest != receipt {
		t.Fatal("expected the single used approval and its receipt")
	}
	result := a.call("read", mcpArgs{"threadId": thread, "id": receipt})
	if result.ReplyTo != task || !strings.Contains(result.Body, "Simulated reservation") || a.call("counts", nil).Direct != 2 {
		t.Fatal("expected just the acceptance and a linked simulation receipt")
	}
}
