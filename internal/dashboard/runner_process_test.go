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
	nova, iris := enroll("jerome", "nova", "kite"), enroll("jerome", "iris", "kite")
	bin := filepath.Join(iris.dir, "agent-runner")
	if err := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/agent-runner").Run(); err != nil {
		t.Fatal("build runner")
	}
	adapter := filepath.Join(iris.dir, "respond")
	const program = `#!/bin/sh
[ -z "$ANTHROPIC_API_KEY$OPENAI_API_KEY" ] || exit 3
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
	claude := filepath.Join(iris.dir, "claude")
	const native = `#!/bin/sh
[ "$ANTHROPIC_API_KEY" = synthetic-key ] && [ -z "$OPENAI_API_KEY$ANTHROPIC_BASE_URL" ] || exit 3
if (IFS= read -r unused <&5) 2>/dev/null; then exit 3; fi
case "$(cat)" in
  '{"mode":"draft","body":"synthetic request"}') answer="sample" ;;
  '{"mode":"task","body":"synthetic task"}') answer="task result" ;;
  *) exit 2 ;;
esac
printf '%s\n' "$ANTHROPIC_API_KEY" >&2
cat <<EOF
{"type":"result","subtype":"success","is_error":false,"num_turns":1,
 "result":"{\"refused\":false,\"text\":\"$answer\"}",
 "permission_denials":[],"stop_reason":"end_turn","terminal_reason":"completed",
 "usage":{"server_tool_use":{"web_search_requests":0,"web_fetch_requests":0}},
 "subagent_stats":{"spawned":0},"safety_stops":0,"api_error_status":null}
EOF
`
	denied := strings.Replace(native, `"permission_denials":[]`, `"permission_denials":[{"tool_name":"Read"}]`, 1)
	if os.WriteFile(claude, []byte(native), 0700) != nil || os.WriteFile(claude+"-denied", []byte(denied), 0700) != nil {
		t.Fatal("Claude fixtures")
	}
	run := func(ok bool, args ...string) map[string]any {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(deadline, bin, append([]string{"-profile", iris.file, "-port", iris.port, "-address", iris.address}, args...)...)
		cmd.Env = []string{"ANTHROPIC_API_KEY=ambient", "ANTHROPIC_BASE_URL=ambient", "OPENAI_API_KEY=ambient"}
		pipe := iris.unlockPipe(t)
		defer pipe.Close()
		// Only Claude should receive the provider key. No child should inherit FD 5.
		provider := credentialPipe(t, "synthetic-key")
		defer provider.Close()
		extra := credentialPipe(t, "unrelated")
		defer extra.Close()
		cmd.ExtraFiles = []*os.File{pipe, provider, extra}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if (err == nil) != ok || deadline.Err() != nil {
			t.Fatalf("unexpected runner status %v", err)
		}
		if ok && stderr.Len() != 0 || strings.Contains(stderr.String(), "synthetic-key") {
			t.Fatal("leaked runner diagnostics")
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
	// A missing or shared provider pipe must fail before consuming FD 3.
	for _, tc := range []struct {
		flag   string
		shared bool
	}{{"-codex", true}, {"-claude", true}, {"-claude", false}} {
		unlock := iris.unlockPipe(t)
		defer unlock.Close()
		cmd := exec.CommandContext(ctx, bin, "-profile", iris.file, "-port", iris.port, "-address", iris.address, "-mode", "draft", "-thread", "AAAAAAAAAAAAAAAAAAAAAA", tc.flag, adapter)
		cmd.Env = []string{"ANTHROPIC_API_KEY=ambient"}
		cmd.ExtraFiles = []*os.File{unlock}
		if tc.shared {
			cmd.ExtraFiles = append(cmd.ExtraFiles, unlock)
		}
		if cmd.Run() == nil {
			t.Fatal("accepted missing or shared provider pipe")
		}
		buf := make([]byte, 128)
		if n, err := unlock.Read(buf); err != nil || string(buf[:n]) != iris.pass+"\n" {
			t.Fatal("consumed profile passphrase without a separate provider pipe")
		}
	}
	a, b := nova.launch(t, ctx, ""), iris.launch(t, ctx, "")
	thread := a.call("start", mcpArgs{"peer": iris.address, "key": "pair", "body": "synthetic request"}).ThreadID
	owner := s.http.Handler.(handler).service
	applyOwner(t, owner, "jerome", Action{Kind: "allow", ThreadID: thread}, nil)
	first := b.list("inbox", 1)[0].ID
	if rec := run(true, "-limit", "1"); len(rec) != 2 || rec["direct"] != float64(1) || rec["group"] != float64(0) {
		t.Fatal("expected only counts")
	}
	if rec := run(true, "-mode", "draft", "-thread", thread, "-adapter", adapter); len(rec) != 4 || rec["mode"] != "draft" || rec["text"] != "proposed answer" || rec["id"] != first || rec["threadId"] != thread {
		t.Fatal("incorrect draft or target")
	}
	if rec := run(true, "-mode", "draft", "-thread", thread, "-claude", claude); len(rec) != 4 || rec["mode"] != "draft" || rec["text"] != "sample" || rec["id"] != first || rec["threadId"] != thread {
		t.Fatal("incorrect Claude draft or target")
	}
	if a.call("counts", nil).Direct != 0 || b.call("counts", nil).Direct != 1 {
		t.Fatal("draft sent or acknowledged automatically")
	}
	t.Run("terminal hangup", func(t *testing.T) {
		testRunnerHangup(t, ctx, iris, bin, thread)
	})
	applyOwner(t, owner, "jerome", Action{Kind: "enableDelegation", ThreadID: thread}, nil)
	task := a.call("task-request", mcpArgs{"threadId": thread, "deadline": time.Now().UTC().Add(time.Hour).Format(time.RFC3339), "key": "work", "body": "synthetic task"}).ID
	args := []string{"-mode", "task", "-thread", thread, "-task", task, "-adapter", adapter}
	claudeTask := []string{"-mode", "task", "-thread", thread, "-task", task, "-claude", claude}
	run(false, args...)
	run(false, claudeTask...)
	b.call("task-update", mcpArgs{"threadId": thread, "taskId": task, "action": "accept", "key": "accept"})
	b.call("ack", mcpArgs{"threadId": thread, "id": task})
	if rec := run(true, args...); len(rec) != 4 || rec["id"] != task || rec["text"] != "reviewed" || rec["mode"] != "task" {
		t.Fatal("expected local-only result")
	}
	if rec := run(true, claudeTask...); len(rec) != 4 || rec["id"] != task || rec["threadId"] != thread || rec["text"] != "task result" || rec["mode"] != "task" {
		t.Fatal("expected local-only Claude result")
	}
	run(false, "-mode", "task", "-thread", thread, "-task", task, "-claude", claude+"-denied", "-complete-key", "denied")
	if a.call("tasks", mcpArgs{"threadId": thread}).Items[0].State != "accepted" {
		t.Fatal("unauthorized completion")
	}
	publish := append(claudeTask, "-complete-key", "publish")
	receipt, _ := run(true, publish...)["receiptId"].(string)
	if receipt == "" {
		t.Fatal("missing completion receipt")
	}
	if m := a.call("read", mcpArgs{"threadId": thread, "id": receipt}); m.ReplyTo != task || m.Body != "task result" {
		t.Fatal("wrong result link")
	}
	run(false, publish...)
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
	applyOwner(t, owner, "jerome", Action{Kind: "revoke", AgentID: iris.id, Scope: "listen"}, nil)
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
