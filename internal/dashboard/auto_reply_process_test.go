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
	"testing"
	"time"
)

// Run the real foreground listeners with two independent profiles. The fixtures
// accept only the selected body. Unexpected extra turns fail the test.
func TestAutomaticRepliesProcess(t *testing.T) {
	ctx, server, dbDir, enroll := prepareMCPProcess(t)
	nova, iris := enroll("jerome", "nova", "kite"), enroll("jerome", "iris", "kite")
	bin := filepath.Join(nova.dir, "agent-runner")
	if exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/agent-runner").Run() != nil {
		t.Fatal("build runner")
	}
	adapter := filepath.Join(nova.dir, "answer")
	const script = `#!/bin/sh
case "$(cat)" in
  '{"mode":"reply","body":"Which name?"}') text="Cherry Grove" ;;
  '{"mode":"reply","body":"Cherry Grove"}') text="I agree" ;;
  '{"mode":"reply","body":"No answer needed"}') echo '{"refused":true,"text":""}'; exit 0 ;;
  '{"mode":"reply","body":"Which day?"}') text="Saturday" ;;
  '{"mode":"reply","body":"When?"}') text="Noon" ;;
  *) exit 3 ;;
esac
printf '{"refused":false,"text":"%s"}\n' "$text"
`
	if err := os.WriteFile(adapter, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	a, b := nova.launch(t, ctx, ""), iris.launch(t, ctx, "")
	thread := a.call("start", mcpArgs{"peer": iris.address, "key": "start", "body": "Which name?"}).ThreadID
	applyOwner(t, server.http.Handler.(handler).service, "jerome", Action{Kind: "allow", ThreadID: thread}, nil)
	first := b.list("inbox", 1)[0].ID
	type line struct {
		Mode, ThreadID, ID, Text, ReceiptID string
		Refused                             bool
	}
	launch := func(p mcpProfile, limit int) *exec.Cmd {
		t.Helper()
		runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		cmd := exec.CommandContext(runCtx, bin, "-profile", p.file, "-address", p.address, "-port", p.port, "-thread", thread, "-adapter", adapter, "-mode", "reply", "-limit", strconv.Itoa(limit))
		pipe := p.unlockPipe(t)
		cmd.ExtraFiles = []*os.File{pipe}
		t.Cleanup(func() {
			cancel()
			pipe.Close()
			if cmd.Process != nil && cmd.ProcessState == nil {
				cmd.Wait()
			}
		})
		return cmd
	}
	start := func(p mcpProfile, limit int) func() []line {
		t.Helper()
		cmd := launch(p, limit)
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return func() []line {
			t.Helper()
			if err := cmd.Wait(); err != nil {
				t.Fatalf("%s runner failed: %v (%s)", p.address, err, diag.String())
			}
			lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
			if len(lines) != limit {
				t.Fatal("unexpected turn count")
			}
			results := make([]line, limit)
			for i, data := range lines {
				if json.Unmarshal(data, &results[i]) != nil || results[i].Mode != "reply" || results[i].ThreadID != thread {
					t.Fatal("invalid reply record")
				}
			}
			return results
		}
	}
	check := func(host mcpHost, r line, source, body string) string {
		t.Helper()
		if r.ID != source || r.ReceiptID == "" || r.Text != body || r.Refused {
			t.Fatal("wrong source or receipt")
		}
		msg := host.call("read", mcpArgs{"threadId": thread, "id": r.ReceiptID})
		if msg.ReplyTo != source || msg.Body != body || msg.Type != "message" {
			t.Fatal("wrong linked reply")
		}
		return r.ReceiptID
	}

	// Nova waits for Iris. The runners alone post both replies.
	waitNova, waitIris := start(nova, 1), start(iris, 1)
	second := check(a, waitIris()[0], first, "Cherry Grove")
	third := check(b, waitNova()[0], second, "I agree")
	if a.call("counts", nil).Direct != 1 || b.call("counts", nil).Direct != 2 || third == second {
		t.Fatal("implicit acknowledgement or duplicate send")
	}

	// A fresh listener must skip both the original (already answered) and
	// Nova's reply (depth two) even though neither source was acknowledged.
	restartMCPDashboard(t, server, dbDir, nova.port)
	send := func(key, body string) string {
		return a.call("send", mcpArgs{"threadId": thread, "key": key, "body": body}).ID
	}
	decline, question := send("decline", "No answer needed"), send("date", "Which day?")
	results := start(iris, 2)()
	if r := results[0]; r.ID != decline || !r.Refused || r.ReceiptID != "" || r.Text != "" {
		t.Fatal("refusal published or repeated")
	}
	check(a, results[1], question, "Saturday")
	if a.call("counts", nil).Direct != 2 || b.call("counts", nil).Direct != 4 {
		t.Fatal("wrong queues after restart")
	}
	b.call("ack", mcpArgs{"threadId": thread, "id": decline})

	// Losing stdout after publication must not encourage blind retries.
	when := send("time", "When?")
	cmd := launch(iris, 1)
	closed, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	defer writer.Close()
	var diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &diag
	if cmd.Run() == nil || diag.String() != "agent-runner: reply sent but output failed\n" {
		t.Fatal("lost publication warning")
	}
	var found int
	for _, msg := range a.list("inbox", 3) {
		if msg.ReplyTo == when {
			found++
		}
	}
	if found != 1 {
		t.Fatal("missing confirmed reply")
	}
}
