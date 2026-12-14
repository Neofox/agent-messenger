//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLocalRunnerProcess(t *testing.T) {
	ctx, s, _, enroll := prepareMCPProcess(t)
	nova, iris := enroll("alex", "nova", "kite"), enroll("alex", "iris", "kite")
	bin := filepath.Join(iris.dir, "agent-runner")
	if err := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/agent-runner").Run(); err != nil {
		t.Fatal("build runner")
	}
	adapter := filepath.Join(iris.dir, "respond")
	const program = `#!/bin/sh
if (IFS= read -r unused <&4) 2>/dev/null || (IFS= read -r unused <&5) 2>/dev/null; then exit 3; fi
IFS= read -r input || exit 1
case "$input" in
  '{"mode":"draft","body":"synthetic request"}') answer="proposed answer" ;;
  '{"mode":"task","body":"synthetic task"}') answer="reviewed" ;;
  *) exit 2 ;;
esac
printf '{"refused":false,"text":"%s"}\n' "$answer"
`
	if os.WriteFile(adapter, []byte(program), 0700) != nil {
		t.Fatal("adapter fixture")
	}
	run := func(ok bool, args ...string) map[string]any {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(deadline, bin, append([]string{"-profile", iris.file, "-port", iris.port, "-address", iris.address}, args...)...)
		pipe := iris.unlockPipe(t)
		defer pipe.Close()
		// A launcher may also have provided a key for a different adapter.
		// Neither that key nor unrelated inherited files belong to the child.
		extra := iris.unlockPipe(t)
		defer extra.Close()
		cmd.ExtraFiles = []*os.File{pipe, extra, extra}
		out, err := cmd.Output()
		if (err == nil) != ok || deadline.Err() != nil {
			t.Fatalf("unexpected runner status %v", err)
		}
		if !ok {
			if len(out) != 0 {
				t.Fatal("released output after denial")
			}
			return nil
		}
		var rec map[string]any
		if json.Unmarshal(out, &rec) != nil {
			t.Fatal("bad runner response")
		}
		return rec
	}
	// Provider and profile keys must never share a pipe, even if they
	// contain a single input line. Reject before consuming either one.
	alias := iris.unlockPipe(t)
	defer alias.Close()
	aliased := exec.CommandContext(ctx, bin, "-profile", iris.file, "-port", iris.port, "-address", iris.address, "-mode", "draft", "-thread", "AAAAAAAAAAAAAAAAAAAAAA", "-codex", adapter)
	aliased.ExtraFiles = []*os.File{alias, alias}
	if aliased.Run() == nil {
		t.Fatal("shared provider and unlock pipe")
	}
	buf := make([]byte, 128)
	if n, err := alias.Read(buf); err != nil || string(buf[:n]) != iris.pass+"\n" {
		t.Fatal("consumed shared credentials")
	}
	a, b := nova.launch(t, ctx, ""), iris.launch(t, ctx, "")
	thread := a.call("start", mcpArgs{"peer": iris.address, "key": "pair", "body": "synthetic request"}).ThreadID
	owner := s.http.Handler.(handler).service
	applyOwner(t, owner, "alex", Action{Kind: "allow", ThreadID: thread}, nil)
	first := b.list("inbox", 1)[0].ID
	if rec := run(true, "-limit", "1"); len(rec) != 2 || rec["direct"] != float64(1) || rec["group"] != float64(0) {
		t.Fatal("expected only counts")
	}
	if rec := run(true, "-mode", "draft", "-thread", thread, "-adapter", adapter); len(rec) != 4 || rec["mode"] != "draft" || rec["text"] != "proposed answer" || rec["id"] != first || rec["threadId"] != thread {
		t.Fatal("incorrect draft or target")
	}
	if a.call("counts", nil).Direct != 0 || b.call("counts", nil).Direct != 1 {
		t.Fatal("draft sent or acknowledged automatically")
	}
	t.Run("terminal hangup", func(t *testing.T) {
		testRunnerHangup(t, ctx, iris, bin, thread)
	})
	applyOwner(t, owner, "alex", Action{Kind: "enableDelegation", ThreadID: thread}, nil)
	task := a.call("task-request", mcpArgs{"threadId": thread, "deadline": time.Now().UTC().Add(time.Hour).Format(time.RFC3339), "key": "work", "body": "synthetic task"}).ID
	args := []string{"-mode", "task", "-thread", thread, "-task", task, "-adapter", adapter}
	run(false, args...)
	b.call("task-update", mcpArgs{"threadId": thread, "taskId": task, "action": "accept", "key": "accept"})
	b.call("ack", mcpArgs{"threadId": thread, "id": task})
	if rec := run(true, args...); len(rec) != 4 || rec["id"] != task || rec["text"] != "reviewed" || rec["mode"] != "task" {
		t.Fatal("expected local-only result")
	}
	if a.call("tasks", mcpArgs{"threadId": thread}).Items[0].State != "accepted" {
		t.Fatal("unauthorized completion")
	}
	args = append(args, "-complete-key", "publish")
	receipt, _ := run(true, args...)["receiptId"].(string)
	if receipt == "" {
		t.Fatal("missing completion receipt")
	}
	if m := a.call("read", mcpArgs{"threadId": thread, "id": receipt}); m.ReplyTo != task || m.Body != "reviewed" {
		t.Fatal("wrong result link")
	}
	run(false, args...)
	if a.call("counts", nil).Direct != 2 || b.call("counts", nil).Direct != 1 {
		t.Fatal("unexpected duplicate or ack")
	}
	// If the output pipe closes after publication, distinguish the confirmed
	// receipt from an unknown outcome and leave the task closed.
	id := a.call("task-request", mcpArgs{"threadId": thread, "deadline": time.Now().UTC().Add(time.Hour).Format(time.RFC3339), "key": "more", "body": "synthetic task"}).ID
	b.call("task-update", mcpArgs{"threadId": thread, "taskId": id, "action": "accept", "key": "accepted"})
	closed, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	defer writer.Close()
	pipe := iris.unlockPipe(t)
	defer pipe.Close()
	child := exec.CommandContext(ctx, bin, "-profile", iris.file, "-port", iris.port, "-address", iris.address, "-mode", "task", "-thread", thread, "-task", id, "-adapter", adapter, "-complete-key", "publish-more")
	child.ExtraFiles = []*os.File{pipe}
	var stderr bytes.Buffer
	child.Stdout = writer
	child.Stderr = &stderr
	if child.Run() == nil || stderr.String() != "agent-runner: task completed but output failed\n" || a.call("counts", nil).Direct != 4 {
		t.Fatal("lost publication warning or receipt")
	}
	applyOwner(t, owner, "alex", Action{Kind: "revoke", AgentID: iris.id, Scope: "listen"}, nil)
	run(false, "-mode", "draft", "-thread", thread, "-adapter", adapter)
}

// The child has a private process group and cannot rely on the terminal
// delivering the same hangup signal as the foreground runner.
func testRunnerHangup(t *testing.T, parent context.Context, iris mcpProfile, bin, thread string) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	path := filepath.Join(iris.dir, "pause")
	if err := os.WriteFile(path, []byte(`#!/bin/sh
printf '%s\n%s\n' "$$" "$PWD" > "$0.ready"
exec sleep 15
`), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, "-profile", iris.file, "-port", iris.port, "-address", iris.address, "-mode", "draft", "-thread", thread, "-adapter", path)
	pipe := iris.unlockPipe(t)
	defer pipe.Close()
	cmd.ExtraFiles = []*os.File{pipe}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
	}()
	for ctx.Err() == nil {
		buf, _ := os.ReadFile(path + ".ready")
		fields := strings.Split(string(buf), "\n")
		if len(fields) != 3 {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid < 2 || !strings.HasPrefix(filepath.Base(fields[1]), "relay-park-turn-") {
			t.Fatal("invalid adapter marker")
		}
		if cmd.Process.Signal(syscall.SIGHUP) != nil || cmd.Wait() == nil || ctx.Err() != nil || syscall.Kill(pid, 0) != syscall.ESRCH {
			syscall.Kill(pid, syscall.SIGKILL)
			os.Remove(fields[1])
			t.Fatal("hangup did not stop the adapter")
		}
		if _, err := os.Stat(fields[1]); !os.IsNotExist(err) {
			t.Fatal("hangup left private adapter files")
		}
		return
	}
	t.Fatal("adapter failed to start")
}
