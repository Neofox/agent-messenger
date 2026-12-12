package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func privateTemp(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, root)
	}
	return root
}

func checkRemoved(t *testing.T, root string) {
	t.Helper()
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("rehearsal cleanup incomplete")
	}
}

func TestRehearsal(t *testing.T) {
	root := privateTemp(t)
	var log bytes.Buffer
	if run(&log) != nil {
		t.Fatal("rehearsal failed")
	}
	checkRemoved(t, root)

	// An exact allowlist catches missing checks and any additional diagnostics.
	want := []string{
		"start -", "a-to-b 201", "lost-wake 200", "repeat-wake 200",
		"b-pending 200", "b-fetch 200", "restart -", "b-restored 200",
		"retry 200", "b-single 200", "b-refetch 200", "b-ack 204", "reopen -", "b-clear 200",
		"reply-b-to-a 201", "a-wake 200", "a-check 200", "a-fetch 200", "a-ack 204", "a-clear 200",
		"scheduled-send 201", "scheduled-tick -", "scheduled-check 200", "scheduled-fetch 200", "scheduled-ack 204", "scheduled-clear 200",
		"session-send 201", "session-start -", "session-check 200", "session-fetch 200", "session-ack 204", "session-clear 200",
		"rotated-denied 401", "replacement 200", "overlap 429", "wait-revoked 401",
		"revoked-denied 401", "mailbox-retained 200", "outstanding-send 201", "outstanding-check 200",
		"wait-withdrawn 403", "withdrawn-read 403", "withdrawn-inbox 403", "withdrawn-send 403",
		"shutdown -", "cleanup -",
	}
	checkOutput(t, &log, want)
}

func checkOutput(t *testing.T, log *bytes.Buffer, want []string) {
	t.Helper()
	for i, step := range want {
		line, err := log.ReadString('\n')
		stamp, result, ok := strings.Cut(line, " ")
		if err != nil || !ok || result != step+" ok\n" {
			t.Fatalf("unexpected or missing result at step %d", i+1)
		}
		if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil || !strings.HasSuffix(stamp, "Z") {
			t.Fatalf("invalid UTC timestamp at step %d", i+1)
		}
	}
	if log.Len() != 0 {
		t.Fatal("unexpected diagnostic output")
	}
}

type brokenOutput struct {
	root         string
	sawMailbox   bool
	afterFailure bytes.Buffer
}

func (w *brokenOutput) Write(p []byte) (int, error) {
	if w.sawMailbox {
		return w.afterFailure.Write(p)
	}
	entries, err := os.ReadDir(w.root)
	if err == nil && len(entries) == 1 && entries[0].IsDir() {
		w.sawMailbox = true
	}
	return 0, errors.New("private writer diagnostic")
}

func TestRehearsalEarlyFailure(t *testing.T) {
	w := &brokenOutput{root: privateTemp(t)}
	if err := run(w); err == nil || err.Error() != "rehearsal failed" {
		t.Fatal("missing or unsafe error")
	}
	if !w.sawMailbox {
		t.Fatal("failure occurred before startup")
	}
	checkRemoved(t, w.root)
	checkOutput(t, &w.afterFailure, []string{"shutdown -", "cleanup -"})
}

func TestRehearsalClosedPipe(t *testing.T) {
	const helper = "REHEARSAL_CLOSED_PIPE_CHILD"
	if os.Getenv(helper) == "1" {
		os.Args = os.Args[:1]
		main()
		os.Exit(0) // Do not let the test harness write to the pipe.
	}

	root := privateTemp(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal("pipe setup failed")
	}
	defer writer.Close()
	if reader.Close() != nil {
		t.Fatal("pipe reader close failed")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRehearsalClosedPipe$")
	cmd.Env = append(os.Environ(), helper+"=1")
	var diagnostic bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &diagnostic
	var exit *exec.ExitError
	if !errors.As(cmd.Run(), &exit) || ctx.Err() != nil {
		t.Fatal("expected a failed rehearsal exit")
	}
	checkRemoved(t, root)
	stamp, result, ok := strings.Cut(diagnostic.String(), " ")
	if exit.ExitCode() != 1 || !ok || result != "rehearsal - failed\n" {
		t.Fatal("unexpected exit or failure diagnostic")
	}
	if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil || !strings.HasSuffix(stamp, "Z") {
		t.Fatal("invalid failure timestamp")
	}
}
