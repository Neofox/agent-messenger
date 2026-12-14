//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the real adapters with two private profiles and an uninvited peer.
// Text travels only through the private input pipe or explicit MCP arguments.
func TestMCPProcessTasks(t *testing.T) {
	ctx, s, dir, enroll := prepareMCPProcess(t)
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	third := enroll("jerome", "fern", "kite")
	sender := nova.launch(t, ctx, "")
	receiver := iris.launch(t, ctx, "")
	cli := func(p mcpProfile, body string, args ...string) mcpResult {
		t.Helper()
		input := p.pass + "\n"
		if body != "" {
			input += body + "\n"
		}
		argv := append([]string{"-profile", p.file, "-port", p.port}, args...)
		cmd := exec.CommandContext(ctx, filepath.Join(p.dir, "agent"), argv...)
		cmd.Stdin = strings.NewReader(input)
		data, err := cmd.Output()
		var result mcpResult
		if err != nil || strings.Contains(string(data), "synthetic ") || json.Unmarshal(data, &result) != nil {
			t.Fatal("unexpected CLI task response", args[0])
		}
		return result
	}
	thread := sender.call("start", mcpArgs{"peer": iris.address, "key": "contact", "body": "synthetic contact"}).ThreadID
	manage := func(kind string) {
		t.Helper()
		applyOwner(t, s.http.Handler.(handler).service, "jerome", Action{Kind: kind, ThreadID: thread}, nil)
	}
	manage("allow")
	target := mcpArgs{"threadId": thread}
	first := receiver.list("inbox", 1)[0]
	receiver.call("ack", mcpArgs{"threadId": thread, "id": first.ID})
	deadline := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	ask := mcpArgs{"threadId": thread, "deadline": deadline, "key": "review", "body": "synthetic review"}
	sender.denied("task-request", ask)
	manage("enableDelegation")
	third.transfer(t, ctx, "denied", "tasks", thread)
	id := sender.call("task-request", ask).ID
	if id == "" || cli(nova, ask["body"], "task-request", thread, "review", deadline).ID != id {
		t.Fatal("cross-adapter request retry")
	}
	wantState := func(state, latest string) {
		t.Helper()
		got := sender.call("tasks", target)
		if !got.Enabled || len(got.Items) != 1 || got.Items[0].ID != id || got.Items[0].From != nova.address || got.Items[0].State != state || got.Items[0].Latest != latest || got.Items[0].Deadline != deadline {
			t.Fatal("unexpected task metadata", state)
		}
	}
	wantState("requested", id)
	if receiver.call("read", mcpArgs{"threadId": thread, "id": id}).Body != ask["body"] {
		t.Fatal("missing request body")
	}
	act := mcpArgs{"threadId": thread, "taskId": id, "action": "accept", "key": "take"}
	sender.denied("task-update", act)
	accepted := cli(iris, "", "task-update", thread, id, "take", "accept").ID
	if accepted == "" || receiver.call("task-update", act).ID != accepted {
		t.Fatal("cross-adapter accept retry")
	}
	s = restartMCPDashboard(t, s, dir, nova.port)
	wantState("accepted", accepted)
	receiver.denied("task-request", mcpArgs{"threadId": thread, "key": "loop", "body": "synthetic recursion", "deadline": deadline})
	outcome := mcpArgs{"threadId": thread, "taskId": id, "action": "complete", "key": "report", "result": "synthetic reviewed text"}
	latest := cli(iris, outcome["result"], "task-update", thread, id, "report", "complete").ID
	if latest == "" || receiver.call("task-update", outcome).ID != latest {
		t.Fatal("cross-adapter result retry")
	}
	wantState("completed", latest)
	if result := sender.call("read", mcpArgs{"threadId": thread, "id": latest}); result.ReplyTo != id || result.Body != outcome["result"] {
		t.Fatal("incorrect result link")
	}
	if sender.call("counts", nil).Direct != 2 || receiver.call("counts", nil).Direct != 1 {
		t.Fatal("implicit acknowledgement or duplicate send")
	}
	outcome["result"] = "changed"
	receiver.denied("task-update", outcome)
	ask["key"] = "next"
	second := sender.call("task-request", ask).ID
	manage("disableDelegation")
	manage("enableDelegation")
	act["taskId"], act["key"] = second, "again"
	receiver.denied("task-update", act)
	if tasks := cli(iris, "", "tasks", thread); !tasks.Enabled || len(tasks.Items) != 2 || tasks.Items[1].State != "stopped" {
		t.Fatal("re-enabled task revived")
	}
	manage("disconnect")
	receiver.denied("tasks", target)
	sender.denied("task-request", ask)
}
