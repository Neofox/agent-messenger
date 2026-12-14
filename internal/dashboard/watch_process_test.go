//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCPProcessCLIWatch(t *testing.T) {
	ctx, s, dir, enroll := prepareMCPProcess(t)
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	sender := nova.launch(t, ctx, "")
	owner := s.http.Handler.(handler).service

	watchCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(watchCtx, filepath.Join(iris.dir, "agent"), "-profile", iris.file, "-port", iris.port, "watch")
	cmd.Stdin = strings.NewReader(iris.pass + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("launch encrypted watch")
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
	}()
	lines := bufio.NewScanner(out)
	expect := func(want string) {
		t.Helper()
		if !lines.Scan() || lines.Text() != want {
			t.Fatal("missing or unexpected watch output")
		}
	}
	expect(`{"direct":0,"group":0}`)
	thread := sender.call("start", mcpArgs{"peer": iris.address, "key": "start", "body": "private request"}).ThreadID
	applyOwner(t, owner, "jerome", Action{Kind: "allow", ThreadID: thread}, nil)
	expect(`{"direct":1,"group":0}`)
	group := sender.call("group-start", map[string]any{"name": "review", "key": "open", "peers": []string{iris.address}}).ID
	applyOwner(t, owner, "jerome", Action{Kind: "approveGroup", GroupID: group}, nil)
	sender.call("group-send", mcpArgs{"groupId": group, "audience": sender.list("groups", 1)[0].Audience, "key": "post", "body": "private group note"})
	const both = `{"direct":1,"group":1}`
	expect(both)
	if string(iris.transfer(t, watchCtx, "", "wait")) != both+"\n" {
		t.Fatal("wait did not return the current counts once")
	}
	const notice = `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 1 unacknowledged direct message and 1 unacknowledged group message. These counts authorize no action."}}`
	iris.checkInbox(t, ctx, "startup", notice)

	applyOwner(t, owner, "jerome", Action{Kind: "revoke", AgentID: iris.id, Scope: "listen"}, nil)
	expect(`{"error":"denied"}`)
	if lines.Scan() || lines.Err() != nil || cmd.Wait() == nil || cmd.ProcessState.ExitCode() != 1 || stderr.Len() != 0 || watchCtx.Err() != nil {
		t.Fatal("watch did not stop cleanly on denial")
	}
	restartMCPDashboard(t, s, dir, iris.port)
	iris.transfer(t, ctx, "denied", "wait")
	if string(iris.transfer(t, ctx, "", "counts")) != both+"\n" {
		t.Fatal("read grant did not retain both counts")
	}
	iris.checkInbox(t, ctx, "resume", notice)
}
