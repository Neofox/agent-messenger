//go:build (linux && !android) || (darwin && !ios)

// Package runnerexec invokes one owner-selected, trusted model adapter.
// The process is not an OS sandbox. It gets no Relay Park credentials.
package runnerexec

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unicode"

	"agent-messenger/internal/clientapi"
)

var errAdapter = errors.New("adapter unavailable")

// ParseResult is common to the Codex and custom transports. A refusal must
// be explicit and cannot smuggle a result into a completion request.
func ParseResult(data []byte) (string, error) {
	var result struct {
		Refused *bool   `json:"refused"`
		Text    *string `json:"text"`
	}
	if len(data) > 4096 || json.Unmarshal(data, &result, json.RejectUnknownMembers(true)) != nil || result.Refused == nil || result.Text == nil {
		return "", errAdapter
	}
	text := *result.Text
	if *result.Refused && text == "" {
		return "", nil
	}
	if *result.Refused || !clientapi.ValidText(text) {
		return "", errAdapter
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return "", errAdapter
		}
	}
	return text, nil
}

// Turn streams exactly one work item to a fresh process. No executable,
// argument, environment value or working directory comes from the network.
func Turn(ctx context.Context, path, mode, body string) (string, error) {
	if !filepath.IsAbs(path) || (mode != "draft" && mode != "task") || !clientapi.ValidText(body) {
		return "", errAdapter
	}
	input, err := json.Marshal(struct {
		Mode string `json:"mode"`
		Body string `json:"body"`
	}{mode, body})
	if err != nil {
		return "", errAdapter
	}
	dir, err := os.MkdirTemp("", "relay-park-turn-")
	if err != nil {
		return "", errAdapter
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(append(input, '\n'))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", errAdapter
	}
	if cmd.Start() != nil {
		return "", errAdapter
	}
	// A descendant may keep stdout open even after its leader exits.
	stop := context.AfterFunc(ctx, func() { stdout.Close() })
	defer stop()
	data, readErr := io.ReadAll(io.LimitReader(stdout, 4097))
	if readErr != nil || len(data) > 4096 {
		cancel()
		stdout.Close()
	}
	waitErr := cmd.Wait()
	// Context cancellation alone does not clean up descendants when the
	// adapter returns normally (including an invalid result).
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if waitErr != nil || ctx.Err() != nil || readErr != nil {
		return "", errAdapter
	}
	return ParseResult(data)
}
