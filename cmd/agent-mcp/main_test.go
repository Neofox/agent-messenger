//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agent-messenger/internal/clientapi"

	"filippo.io/age"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Re-exec the test binary to exercise main with real descriptors (and, under
// go test -race, with the same instrumentation as the parent).
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "run-adapter" {
		os.Args = os.Args[1:]
		main()
		return
	}
	os.Exit(m.Run())
}

const passphrase = "private fixture phrase"
const publicID = "cli_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const address = "@alex/codex"
const marker = "PRIVATE_CANARY"

func fixture(t *testing.T, port int) []string {
	t.Helper()
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("private directory")
	}
	path := filepath.Join(dir, "test.age")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("creating fixture")
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		t.Fatal("creating recipient")
	}
	recipient.SetWorkFactor(10)
	enc, err := age.Encrypt(f, recipient)
	if err != nil {
		t.Fatal("encrypting fixture")
	}
	keys := map[string]string{}
	for i, scope := range []string{"read", "send", "listen"} {
		keys[scope] = strings.Repeat(string(rune('A'+i)), 42) + "A"
	}
	profile := map[string]any{"id": publicID, "address": address, "version": 1, "port": port, "keys": keys}
	if json.NewEncoder(enc).Encode(profile) != nil || enc.Close() != nil || f.Close() != nil {
		t.Fatal("writing fixture")
	}
	return []string{"-profile", path, "-address", address}
}

func adapter(t *testing.T, args []string, pass string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"run-adapter"}, args...)...)
	cmd.Env = append(os.Environ(), "GORACE=atexit_sleep_ms=0")
	if pass != "" {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal("creating pipe")
		}
		t.Cleanup(func() { r.Close(); w.Close() })
		if _, err = w.WriteString(pass + "\n"); err != nil {
			t.Fatal("writing passphrase")
		}
		if pass != "stall" {
			w.Close()
		}
		cmd.ExtraFiles = []*os.File{r}
	}
	return cmd
}

func TestRefusedStartup(t *testing.T) {
	args := fixture(t, 7373)
	for _, test := range []struct {
		name, pass string
		args       []string
	}{
		{"missing FD", "", args},
		{"shared stdin", passphrase, args},
		{"regular file", "", args},
		{"missing address", passphrase, args[:2]},
		{"missing profile", passphrase, args[2:]},
		{"bad passphrase", "other private phrase", args},
		{"wrong address", passphrase, []string{"-profile", args[1], "-address", "@sam/codex"}},
		{"wrong port", passphrase, append(args, "-port", "7374")},
		{"unknown flag", passphrase, append(args, "-unknown", marker)},
		{"duplicate", passphrase, append(args, "-profile", args[1])},
		{"duplicate alerts", passphrase, append(args, "-alerts", "-alerts")},
		{"positional", passphrase, append(args, marker)},
		{"stall", "stall", args},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := adapter(t, test.args, test.pass)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			cmd.Stdin = strings.NewReader(passphrase + "\n")
			if test.name == "shared stdin" {
				cmd.Stdin = cmd.ExtraFiles[0]
			}
			if test.name == "regular file" {
				f, err := os.Open(args[1])
				if err != nil {
					t.Fatal("opening fixture")
				}
				defer f.Close()
				cmd.ExtraFiles = []*os.File{f}
			}
			if cmd.Run() == nil || cmd.ProcessState.ExitCode() != 1 || stdout.Len() != 0 || stderr.String() != "agent-mcp unavailable\n" {
				t.Errorf("expected a bounded failure with a single generic diagnostic (exit %d, stderr bytes %d)", cmd.ProcessState.ExitCode(), stderr.Len())
			}
		})
	}
}

func TestOversizedFrame(t *testing.T) {
	cmd := adapter(t, fixture(t, 7373), passphrase)
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","method":"initialize","id":1,"params":{"private":"` + strings.Repeat(marker, 10000) + `"}}` + "\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if cmd.Run() == nil || cmd.ProcessState.ExitCode() != 1 || stdout.Len() != 0 || stderr.String() != "agent-mcp unavailable\n" {
		t.Fatal("oversized frame did not fail closed")
	}
}

func TestEOFWithBlockedOutput(t *testing.T) {
	for _, failure := range []bool{false, true} {
		name := "EOF"
		if failure {
			name = "bad frame"
		}
		t.Run(name, func(t *testing.T) { blockedOutput(t, failure) })
	}
}

func blockedOutput(t *testing.T, failure bool) {
	cmd := adapter(t, fixture(t, 7373), passphrase)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("opening stdin")
	}
	out, err := cmd.StdoutPipe()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if failure {
		// A launcher can connect both output streams to the same full pipe.
		cmd.Stderr = cmd.Stdout
	}
	if err != nil || cmd.Start() != nil {
		t.Fatal("launching adapter")
	}
	defer cmd.Process.Kill()
	h := &host{t, in, bufio.NewScanner(out), 0}
	h.request("initialize", `{"protocolVersion":"2025-03-26","clientInfo":{"name":"fixture","version":"1"},"capabilities":{}}`, &struct{}{})
	h.write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	// A single legacy batch produces a reply far larger than a pipe buffer.
	// Wait for the first byte to prove the SDK has already started writing.
	batch := make([]string, 512)
	for i := range batch {
		batch[i] = fmt.Sprintf(`{"jsonrpc":"2.0","method":"tools/list","id":%d}`, i+2)
	}
	h.write("[" + strings.Join(batch, ",") + "]")
	var first [1]byte
	if _, err := io.ReadFull(out, first[:]); err != nil || first[0] != '[' {
		t.Fatal("missing batch response")
	}
	if failure {
		h.write("!")
	}
	in.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if failure && cmd.ProcessState.ExitCode() != 1 || !failure && (err != nil || stderr.Len() != 0) {
			t.Fatal("unexpected exit with blocked stdout")
		}
	case <-time.After(3 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatal("adapter stayed alive after input ended with blocked stdout")
	}
}

type host struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Scanner
	id  int
}

func launchHost(t *testing.T, args []string) *host {
	t.Helper()
	cmd := adapter(t, args, passphrase)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("opening stdin")
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("launching adapter")
	}
	h := &host{t, in, bufio.NewScanner(out), 0}
	t.Cleanup(func() {
		in.Close()
		if h.out.Scan() || h.out.Err() != nil {
			t.Error("unexpected protocol output or read error")
		}
		if cmd.Wait() != nil || stderr.Len() != 0 {
			t.Error("unclean exit or diagnostic")
		}
	})
	return h
}

func connect(t *testing.T, args []string, version string) *host {
	t.Helper()
	h := launchHost(t, args)
	var init struct {
		ProtocolVersion string
		Capabilities    map[string]json.RawMessage
	}
	h.request("initialize", fmt.Sprintf(`{"protocolVersion":%q,"clientInfo":{"name":"fixture","version":"1"},"capabilities":{}}`, version), &init)
	if init.ProtocolVersion != version || len(init.Capabilities) != 1 || init.Capabilities["tools"] == nil {
		t.Fatal("unexpected protocol or capabilities")
	}
	h.write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return h
}

func (h *host) write(frame string) {
	h.t.Helper()
	if _, err := fmt.Fprintln(h.in, frame); err != nil {
		h.t.Fatal("sending request")
	}
}

// request returns the public tool error text, if any.
func (h *host) request(method, params string, result any) string {
	h.t.Helper()
	h.id++
	h.write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, h.id, method, params))
	return h.response(h.id, result)
}

func (h *host) response(id int, result any) string {
	h.t.Helper()
	if !h.out.Scan() {
		h.t.Fatal("missing response")
	}
	line := h.out.Text()
	for _, secret := range []string{marker, passphrase, strings.Repeat("A", 42), strings.Repeat("B", 42), strings.Repeat("C", 42), "json:", "unknown tool", "unsupported"} {
		if strings.Contains(line, secret) {
			h.t.Fatal("private input or raw diagnostic in response")
		}
	}
	var reply struct {
		JSONRPC string
		ID      int
		Result  json.RawMessage
		Error   *struct {
			Code    int
			Message string
			Data    json.RawMessage
		}
	}
	if json.Unmarshal([]byte(line), &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != id {
		h.t.Fatal("bad protocol frame")
	}
	if reply.Error != nil {
		if result != nil || reply.Result != nil || reply.Error.Data != nil || reply.Error.Message == "" || len(reply.Error.Message) > 60 {
			h.t.Fatal("unexpected protocol error")
		}
		return ""
	}
	if result == nil {
		var failure struct {
			IsError           bool
			Content           []struct{ Text string }
			StructuredContent json.RawMessage
		}
		if json.Unmarshal(reply.Result, &failure) != nil || !failure.IsError || failure.StructuredContent != nil || len(failure.Content) != 1 || len(failure.Content[0].Text) > 60 || failure.Content[0].Text == "" {
			h.t.Fatal("expected controlled tool failure")
		}
		return failure.Content[0].Text
	}
	if json.Unmarshal(reply.Result, result) != nil {
		h.t.Fatal("bad result")
	}
	return ""
}

func TestLegacyBatch(t *testing.T) {
	h := connect(t, fixture(t, 7373), "2025-03-26")
	h.write(`[{"jsonrpc":"2.0","method":"ping","id":2},{"jsonrpc":"2.0","method":"tools/call","id":3,"params":{"name":"PRIVATE_CANARY"}}]`)
	var replies []struct {
		ID     int
		Result json.RawMessage
		Error  *struct{ Code int }
	}
	if !h.out.Scan() || strings.Contains(h.out.Text(), marker) || json.Unmarshal(h.out.Bytes(), &replies) != nil || len(replies) != 2 ||
		replies[0].ID != 2 || replies[0].Result == nil || replies[1].ID != 3 || replies[1].Error == nil || replies[1].Error.Code != -32602 {
		t.Fatal("incorrect or unsanitized legacy batch response")
	}
}

func TestUnsupportedDiscoveryVersion(t *testing.T) {
	h := launchHost(t, fixture(t, 7373))
	h.write(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"PRIVATE_CANARY"}}}`)
	var reply struct {
		ID    int
		Error struct {
			Code    int
			Message string
			Data    map[string][]string
		}
	}
	if !h.out.Scan() || strings.Contains(h.out.Text(), marker) || json.Unmarshal(h.out.Bytes(), &reply) != nil ||
		reply.ID != 1 || reply.Error.Code != -32022 || reply.Error.Message != "Request rejected" {
		t.Fatal("incorrect or unsanitized discovery error")
	}
	if len(reply.Error.Data) != 1 || !slices.Equal(reply.Error.Data["supported"], mcp.SupportedProtocolVersions()) {
		t.Fatal("expected only supported protocol versions for discovery retry")
	}
}

func TestDiscovery(t *testing.T) {
	h := connect(t, fixture(t, 7373), "2025-06-18")
	// A success containing the literal string "error" stays a single frame.
	h.write(`{"jsonrpc":"2.0","method":"ping","id":"error"}`)
	var pong struct {
		ID     string
		Result json.RawMessage
	}
	if !h.out.Scan() || json.Unmarshal(h.out.Bytes(), &pong) != nil || pong.ID != "error" || pong.Result == nil {
		t.Fatal("invalid ping response")
	}
	var list struct {
		Tools []struct {
			Name, Description string
			Annotations       struct{ ReadOnlyHint, DestructiveHint, IdempotentHint *bool }
			InputSchema       struct {
				Type                 string
				AdditionalProperties *bool
				Properties           map[string]struct {
					Type               string
					Enum               []string
					Pattern            string
					MaxLength          int
					MinItems, MaxItems int
					UniqueItems        bool
					Items              struct {
						Type, Pattern        string
						Required             []string
						AdditionalProperties *bool
						Properties           map[string]struct{ Type string }
					}
				}
				Required []string
			}
		}
	}
	h.request("tools/list", "{}", &list)
	want := map[string]string{
		"identity": "scope", "threads": "", "counts": "", "inbox": "", "start": "body key peer", "send": "body key threadId",
		"ack": "id threadId", "read": "id threadId", "share": "files key kind name threadId",
		"shares": "threadId", "fetch": "id path threadId", "unshare": "id threadId",
		"history": "threadId", "sent": "id threadId",
		"approval-request": "deadline key slot threadId venue", "approval-execute": "key slot taskId threadId venue",
		"tasks": "threadId", "task-inbox": "", "task-request": "body deadline key threadId", "task-update": "action key taskId threadId",
		"group-start": "key name peers", "group-send": "audience body groupId key", "groups": "",
		"group-inbox": "groupId", "group-history": "groupId", "group-read": "groupId id", "group-ack": "groupId id",
		"group-share": "audience files groupId key kind name", "group-shares": "groupId",
		"group-fetch": "groupId id path", "group-unshare": "groupId id",
	}
	for _, tool := range list.Tools {
		fields, ok := want[tool.Name]
		delete(want, tool.Name)
		s, a := tool.InputSchema, tool.Annotations
		group := strings.HasPrefix(tool.Name, "group")
		task := strings.HasPrefix(tool.Name, "task") || strings.HasPrefix(tool.Name, "approval-")
		destructive := tool.Name == "ack" || tool.Name == "unshare" || tool.Name == "group-ack" || tool.Name == "group-unshare" || tool.Name == "task-update" || tool.Name == "approval-execute"
		readOnly := !destructive && tool.Name != "start" && tool.Name != "send" && tool.Name != "share" && tool.Name != "group-start" && tool.Name != "group-send" && tool.Name != "group-share" && tool.Name != "task-request" && tool.Name != "approval-request"
		if !ok || tool.Description == "" || s.Type != "object" || s.AdditionalProperties == nil || *s.AdditionalProperties || s.Properties == nil {
			t.Fatal("missing or open schema")
		}
		if a.ReadOnlyHint == nil || *a.ReadOnlyHint != readOnly || a.DestructiveHint == nil || *a.DestructiveHint != destructive || !readOnly && (a.IdempotentHint == nil || !*a.IdempotentHint) {
			t.Fatal("incorrect effect hints")
		}
		if (task || group || tool.Name == "read" || tool.Name == "sent" || tool.Name == "shares" || tool.Name == "fetch") && !strings.Contains(strings.ToLower(tool.Description), "untrusted") {
			t.Fatal("missing read warning")
		}
		if (task || group || tool.Name == "share" || tool.Name == "shares" || tool.Name == "fetch" || tool.Name == "history" || tool.Name == "sent") && !strings.Contains(strings.ToLower(tool.Description), "host and its provider") {
			t.Fatal("missing provider disclosure warning")
		}
		if tool.Name == "group-share" && (!strings.Contains(tool.Description, "roster") || !strings.Contains(tool.Description, "audience") || !strings.Contains(tool.Description, "64 KiB")) {
			t.Fatal("group share omits audience or upload guidance")
		}
		slices.Sort(s.Required)
		if strings.Join(s.Required, " ") != fields {
			t.Fatal("wrong required arguments")
		}
		names := strings.Fields(fields)
		if tool.Name == "task-update" {
			names = append(names, "result")
		}
		if tool.Name == "send" {
			names = append(names, "type")
			if !slices.Equal(s.Properties["type"].Enum, []string{"message", "question", "proposal", "notification"}) {
				t.Fatal("wrong send type options")
			}
		}
		if tool.Name == "send" || tool.Name == "group-send" {
			names = append(names, "replyTo")
		}
		if tool.Name == "inbox" {
			names = append(names, "after", "view")
			if p := s.Properties["after"]; p.MaxLength != 22 || p.Pattern != "^[A-Za-z0-9_-]{21}[AQgw]$" {
				t.Fatal("missing canonical inbox cursor constraint")
			}
			if !slices.Equal(s.Properties["view"].Enum, []string{"all", "internal", "trusted", "requests", "replies", "notes", "system"}) {
				t.Fatal("missing or incorrect inbox view choices")
			}
		}
		if tool.Name == "group-inbox" || tool.Name == "task-inbox" {
			names = append(names, "after")
		}
		if tool.Name == "history" || tool.Name == "group-history" {
			names = append(names, "before")
			if p := s.Properties["before"]; p.MaxLength != 22 || p.Pattern != "^[A-Za-z0-9_-]{21}[AQgw]$" {
				t.Fatal("missing canonical history cursor constraint")
			}
		}
		if len(names) != len(s.Properties) {
			t.Fatal("extra property")
		}
		for _, name := range names {
			p := s.Properties[name]
			switch name {
			case "peers":
				if p.Type != "array" || p.MinItems != 1 || p.MaxItems != 7 || !p.UniqueItems || p.Items.Type != "string" || p.Items.Pattern == "" {
					t.Fatal("expected bounded distinct terminal addresses")
				}
				continue
			case "action":
				if p.Type != "string" || !slices.Equal(p.Enum, []string{"accept", "decline", "cancel", "complete", "fail"}) {
					t.Fatal("missing task actions")
				}
				continue
			case "result":
				if p.Type != "string" || p.MaxLength != 512 {
					t.Fatal("missing result text bound")
				}
				continue
			case "slot":
				if p.Type != "string" || p.MaxLength != 20 || p.Pattern != clientapi.SlotPattern {
					t.Fatal("missing UTC whole-minute reservation constraint")
				}
				continue
			case "venue":
				if p.Type != "string" || !slices.Equal(p.Enum, []string{"juniper", "willow"}) {
					t.Fatal("missing simulated venue choices")
				}
				continue
			case "deadline":
				if p.Type != "string" || p.MaxLength != 20 || !strings.HasSuffix(p.Pattern, "Z$") {
					t.Fatal("missing UTC deadline bound")
				}
				continue
			case "groupId", "audience", "after", "taskId":
				if p.Type != "string" || p.MaxLength != 22 || p.Pattern != "^[A-Za-z0-9_-]{21}[AQgw]$" {
					t.Fatal("noncanonical group or cursor schema")
				}
				continue
			case "files":
				item := p.Items
				slices.Sort(item.Required)
				if p.Type != "array" || p.MinItems != 1 || p.MaxItems != 32 || item.Type != "object" ||
					item.AdditionalProperties == nil || *item.AdditionalProperties || len(item.Properties) != 2 ||
					!slices.Equal(item.Required, []string{"path", "text"}) || item.Properties["path"].Type != "string" ||
					item.Properties["text"].Type != "string" {
					t.Fatal("expected only a bounded array of inline files")
				}
				continue
			case "kind":
				if p.Type != "string" || !slices.Equal(p.Enum, []string{"file", "folder"}) {
					t.Fatal("missing share kind choices")
				}
				continue
			case "path", "name":
				if p.Type != "string" || name == "path" && p.MaxLength != 240 ||
					name == "name" && tool.Name != "group-start" && p.MaxLength != 80 ||
					tool.Name == "group-start" && (p.MaxLength != 32 || p.Pattern == "") {
					t.Fatal("missing path bound")
				}
				continue
			}
			needsPattern := name != "scope" && name != "type" && name != "body" && name != "view"
			if p.Type != "string" || name == "scope" && !slices.Equal(p.Enum, []string{"read", "send"}) || name == "body" && p.MaxLength != 512 || needsPattern && p.Pattern == "" {
				t.Fatal("missing property constraint")
			}
		}
	}
	if len(want) != 0 {
		t.Fatal("missing tools")
	}
}

func TestCalls(t *testing.T) {
	var count atomic.Int32
	waiting, canceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path != "/api/client/identity" {
			t.Error("unexpected write")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		switch count.Add(1) {
		case 1:
			json.NewEncoder(w).Encode(map[string]string{"id": publicID, "address": address})
		case 2:
			w.WriteHeader(403)
			io.WriteString(w, marker)
		case 3:
			io.WriteString(w, marker)
		case 4:
			close(waiting)
			<-r.Context().Done()
			close(canceled)
		default:
			t.Error("unexpected extra request")
		}
	}))
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	h := connect(t, append(fixture(t, port), "-port", strconv.Itoa(port)), "2025-06-18")
	h.request("tools/list", "{}", &struct{}{})
	h.request("ping", "{}", &struct{}{})
	h.request(marker, "{}", nil)
	for _, params := range []string{
		`{"name":"PRIVATE_CANARY"}`,
		`{"name":"start","arguments":{"peer":"@sam/peer","key":"attempt","body":"\ud800"}}`,
		`{"name":"start","arguments":{"peer":"` + address + `","key":"attempt","body":"PRIVATE_CANARY"}}`,
		`{"name":"identity","arguments":{"scope":"PRIVATE_CANARY"},"arguments":{"scope":"read"}}`,
		`{"name":"read","name":"ack","arguments":{"threadId":"-AAAAAAAAAAAAAAAAAAAAA","id":"--AAAAAAAAAAAAAAAAAAAA"}}`,
		`{"name":"identity","arguments":{"scope":"PRIVATE_CANARY","scope":"send"}}`,
		`{"name":"send","arguments":{"body":"PRIVATE_CANARY"}}`,
		`{"name":"inbox","arguments":null}`,
		`{"name":"counts","arguments":{"cursor":"PRIVATE_CANARY"}}`,
		`{"name":"inbox","arguments":{"after":"PRIVATE_CANARY"}}`,
		`{"name":"inbox","arguments":{"after":null}}`,
		`{"name":"inbox","arguments":{"view":null}}`,
		`{"name":"inbox","arguments":{"view":"PRIVATE_CANARY"}}`,
		`{"name":"inbox","arguments":{"view":"system","view":"all"}}`,
		`{"name":"inbox","arguments":{"view":"internal","after":null}}`,
		`{"name":"inbox","arguments":{"after":"--AAAAAAAAAAAAAAAAAAAB"}}`,
		`{"name":"inbox","arguments":{"after":"--AAAAAAAAAAAAAAAAAAAA","limit":1}}`,
		`{"name":"inbox","arguments":["PRIVATE_CANARY"]}`,
		`{"name":{"PRIVATE_CANARY":1}}`,
	} {
		h.request("tools/call", params, nil)
	}
	if h.request("tools/call", `{"name":"identity","arguments":{"scope":"read","key":"PRIVATE_CANARY"}}`, nil) != "Invalid tool arguments" {
		t.Error("expected invalid tool arguments")
	}
	if count.Load() != 0 {
		t.Fatal("unexpected dashboard call on startup, discovery or invalid input")
	}
	var result struct {
		Content           []struct{ Type, Text string }
		StructuredContent map[string]string
	}
	h.request("tools/call", `{"name":"identity","arguments":{"scope":"read"}}`, &result)
	var decoded map[string]string
	if len(result.Content) != 1 || result.Content[0].Type != "text" || json.Unmarshal([]byte(result.Content[0].Text), &decoded) != nil || !reflect.DeepEqual(decoded, result.StructuredContent) || !reflect.DeepEqual(decoded, map[string]string{"id": publicID, "address": address}) {
		t.Fatal("inconsistent public identity result")
	}
	if h.request("tools/call", `{"name":"threads"}`, nil) != "Operation denied" {
		t.Error("expected denial for forbidden identity")
	}
	if h.request("tools/call", `{"name":"inbox","arguments":{}}`, nil) != "Operation unavailable" {
		t.Error("expected unavailable for malformed dashboard response")
	}
	h.write(`{"jsonrpc":"2.0","id":100,"method":"tools/call","params":{"name":"start","arguments":{"peer":"@sam/muse","key":"attempt","body":"PRIVATE_CANARY"}}}`)
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("identity check never started")
	}
	h.write(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":100}}`)
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("identity check not canceled")
	}
	// This negotiated version still responds to canceled calls.
	h.response(100, nil)
	h.request("ping", "{}", &struct{}{})
	if count.Load() != 4 {
		t.Fatal("missing verification or unexpected retry")
	}
}

func inboxPage() string {
	items := make([]string, 25)
	for i := range items {
		items[i] = fmt.Sprintf(`{"threadId":"-AAAAAAAAAAAAAAAAAAAAA","id":"%021dA","from":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":"","origin":"trusted","kind":"note","type":"message"}`, i)
	}
	return `{"items":[` + strings.Join(items, ",") + `],"next":"000000000000000000024A","remaining":38}`
}

func TestInboxPages(t *testing.T) {
	const after = `{"after":"000000000000000000024A"}`
	const last = `{"items":[],"remaining":0}`
	const system = `{"items":[{"kind":"contact_approved","threadId":"-AAAAAAAAAAAAAAAAAAAAA","peer":"@sam/system"}],"remaining":0}`
	first := inboxPage()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
			t.Error("expected read grant")
		}
		n := requests.Add(1)
		if n%2 == 1 {
			if r.URL.RequestURI() != "/api/client/identity" || string(body) != `{"scope":"read"}` {
				t.Error("expected identity check")
			}
			io.WriteString(w, `{"id":"`+publicID+`","address":"`+address+`"}`)
			return
		}
		if r.URL.RequestURI() != "/api/client/inbox" {
			t.Error("unexpected operation")
		}
		switch {
		case n == 2 && string(body) == "{}":
			io.WriteString(w, first)
		case n == 4 && string(body) == after:
			io.WriteString(w, last)
		case n == 6 && string(body) == `{"view":"system"}`:
			io.WriteString(w, system)
		case n == 8 && string(body) == "{}":
			io.WriteString(w, `{"items":[],"remaining":0,"next":"PRIVATE_CANARY"}`)
		default:
			t.Error("unexpected inbox request")
		}
	}))
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	h := connect(t, append(fixture(t, port), "-port", strconv.Itoa(port)), "2025-06-18")
	for i, tc := range []struct{ params, page string }{
		{`{"name":"inbox"}`, first},
		{`{"name":"inbox","arguments":` + after + `}`, last},
		{`{"name":"inbox","arguments":{"view":"system"}}`, system},
	} {
		var got struct {
			Content           []struct{ Type, Text string }
			StructuredContent map[string]any
		}
		h.request("tools/call", tc.params, &got)
		var want, decoded map[string]any
		if requests.Load() != int32(2*(i+1)) || len(got.Content) != 1 || got.Content[0].Type != "text" ||
			json.Unmarshal([]byte(tc.page), &want) != nil || json.Unmarshal([]byte(got.Content[0].Text), &decoded) != nil ||
			!reflect.DeepEqual(decoded, want) || !reflect.DeepEqual(got.StructuredContent, want) {
			t.Fatal("unexpected request count or inconsistent page")
		}
	}
	if h.request("tools/call", `{"name":"inbox","arguments":{}}`, nil) != "Operation unavailable" || requests.Load() != 8 {
		t.Fatal("expected controlled error for invalid page")
	}
}

func TestHistoryAndSentCalls(t *testing.T) {
	const thread = "-AAAAAAAAAAAAAAAAAAAAA"
	const id = "--AAAAAAAAAAAAAAAAAAAA"
	const threadField = `"threadId":"` + thread + `"`
	const target = `{` + threadField + `,"id":"` + id + `"}`
	const fields = threadField + `,"id":"` + id + `","from":"` + address + `","to":"@sam/nova","kind":"note","type":"message","at":"2026-12-13T00:00:00Z","replyTo":""`
	const latest = `{"items":[{` + fields + `}],"remaining":0}`
	const empty = `{"items":[],"remaining":0}`
	const sent = `{` + fields + `,"body":" <fixture> \u2028 "}`
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
			t.Error("expected a read request")
		}
		n := requests.Add(1)
		switch {
		case n%2 == 1 && r.URL.Path == "/api/client/identity" && string(body) == `{"scope":"read"}`:
			io.WriteString(w, `{"id":"`+publicID+`","address":"`+address+`"}`)
		case n == 2 && r.URL.Path == "/api/client/history" && string(body) == `{`+threadField+`}`:
			io.WriteString(w, latest)
		case n == 4 && r.URL.Path == "/api/client/history" && (string(body) == `{"before":"`+id+`",`+threadField+`}` || string(body) == `{`+threadField+`,"before":"`+id+`"}`):
			io.WriteString(w, empty)
		case n == 6 && r.URL.Path == "/api/client/sent" && string(body) == target:
			io.WriteString(w, sent)
		case n == 8 && r.URL.Path == "/api/client/history" && string(body) == `{`+threadField+`}`:
			io.WriteString(w, `{"items":[{`+fields+`,"body":"PRIVATE_CANARY"}],"remaining":0}`)
		default:
			t.Error("unexpected dashboard route or payload")
		}
	}))
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	h := connect(t, append(fixture(t, port), "-port", strconv.Itoa(port)), "2025-06-18")
	for i, tc := range []struct{ params, result string }{
		{`{"name":"history","arguments":{` + threadField + `}}`, latest},
		{`{"name":"history","arguments":{` + threadField + `,"before":"` + id + `"}}`, empty},
		{`{"name":"sent","arguments":` + target + `}`, sent},
	} {
		var got struct {
			Content           []struct{ Type, Text string }
			StructuredContent map[string]any
		}
		h.request("tools/call", tc.params, &got)
		var want, decoded map[string]any
		if requests.Load() != int32(2*(i+1)) || len(got.Content) != 1 || got.Content[0].Type != "text" ||
			strings.Contains(got.Content[0].Text, "<fixture>") || json.Unmarshal([]byte(tc.result), &want) != nil ||
			json.Unmarshal([]byte(got.Content[0].Text), &decoded) != nil || !reflect.DeepEqual(decoded, want) ||
			!reflect.DeepEqual(got.StructuredContent, want) {
			t.Fatal("unexpected request count or inconsistent message data")
		}
	}
	if h.request("tools/call", `{"name":"history","arguments":{`+threadField+`,"before":null}}`, nil) != "Invalid tool arguments" || requests.Load() != 6 {
		t.Fatal("invalid history cursor reached dashboard")
	}
	if h.request("tools/call", `{"name":"history","arguments":{`+threadField+`}}`, nil) != "Operation unavailable" || requests.Load() != 8 {
		t.Fatal("history leaked a body or returned an uncontrolled error")
	}
}

type toolExchange struct{ name, scope, args, result string }

func TestApprovalCalls(t *testing.T) {
	const thread = `"threadId":"-AAAAAAAAAAAAAAAAAAAAA"`
	const task = `"taskId":"--AAAAAAAAAAAAAAAAAAAA"`
	const fields = thread + `,"venue":"juniper","slot":"2032-02-29T12:00:00Z"`
	const request = `{` + fields + `,"key":"-ask","deadline":"2032-02-29T11:59:59Z"}`
	const execute = `{` + fields + `,` + task + `,"key":"-book"}`
	testToolExchanges(t, []toolExchange{
		{"approval-request", "send", request, `{"id":"--AAAAAAAAAAAAAAAAAAAA"}`},
		{"approval-execute", "send", execute, `{"id":"BBBBBBBBBBBBBBBBBBBBBA"}`},
	}, []string{
		`{"name":"approval-request","arguments":` + execute + `}`,
		`{"name":"approval-execute","arguments":` + request + `}`,
		`{"name":"approval-request","arguments":` + strings.Replace(request, "juniper", marker, 1) + `}`,
		`{"name":"approval-execute","arguments":{"approval":"PRIVATE_CANARY",` + execute[1:] + `}`,
	})
}

func TestTaskCalls(t *testing.T) {
	const thread = `"threadId":"-AAAAAAAAAAAAAAAAAAAAA"`
	const id = "--AAAAAAAAAAAAAAAAAAAA"
	const update = thread + `,"taskId":"` + id + `","key":"-update"`
	const deadline = `"deadline":"2026-12-14T12:00:00Z"`
	const open = `{"items":[{` + thread + `,"id":"` + id + `","from":"@alex/nova","nextActor":"` + address + `","nextAction":"report","state":"accepted",` + deadline + `,"latest":"AAAAAAAAAAAAAAAAAAAAAA"}],"remaining":0}`
	calls := []toolExchange{
		{"tasks", "read", `{` + thread + `}`, `{"enabled":true,"items":[{"id":"` + id + `","from":"@alex/nova",` + deadline + `,"state":"requested","latest":"` + id + `"}]}`},
		{"task-inbox", "read", "{}", open},
		{"task-inbox", "read", `{"after":"` + id + `"}`, `{"items":[],"remaining":0}`},
		{"task-request", "send", `{` + thread + `,` + deadline + `,"key":"-ask","body":" fixture "}`, `{"id":"` + id + `"}`},
		{"task-update", "send", `{` + update + `,"action":"accept"}`, `{"id":"AAAAAAAAAAAAAAAAAAAAAA"}`},
		{"task-update", "send", `{` + thread + `,"taskId":"` + id + `","key":"-report","action":"complete","result":" <fixture> "}`, `{"id":"BBBBBBBBBBBBBBBBBBBBBA"}`},
	}
	testToolExchanges(t, calls, []string{
		`{"name":"tasks","arguments":{` + thread + `,"enabled":true}}`,
		`{"name":"task-inbox","arguments":{"view":"all"}}`,
		`{"name":"task-inbox","arguments":{"after":null}}`,
		`{"name":"task-inbox","arguments":{"after":"PRIVATE_CANARY"}}`,
		`{"name":"task-inbox","arguments":{"after":"` + id + `","limit":"1"}}`,
		`{"name":"task-request","arguments":{` + thread + `,"key":"-ask","deadline":"soon","body":"PRIVATE_CANARY"}}`,
		`{"name":"task-update","arguments":{` + update + `,"action":"complete"}}`,
		`{"name":"task-update","arguments":{` + update + `,"action":"accept","result":"PRIVATE_CANARY"}}`,
	})
}

func TestGroupCalls(t *testing.T) {
	const group = "-AAAAAAAAAAAAAAAAAAAAA"
	const id = "--AAAAAAAAAAAAAAAAAAAA"
	const audience = "BBBBBBBBBBBBBBBBBBBBBA"
	const field = `"groupId":"` + group + `"`
	const target = `{` + field + `,"id":"` + id + `"}`
	const fields = field + `,"id":"` + id + `","from":"@alex/nova","at":"2026-12-13T00:00:00Z","replyTo":""`
	const page = `{"items":[{` + fields + `}],"remaining":0}`
	const msg = `{` + fields + `,"body":" <fixture> \u2028 "}`
	const start = `{"name":"team","key":"attempt","peers":["@alex/nova"]}`
	const send = `{` + field + `,"audience":"` + audience + `","key":"other","body":" test "}`
	calls := []toolExchange{
		{"group-start", "send", start, `{"id":"` + group + `"}`},
		{"groups", "read", "{}", `{"items":[{` + field + `,"name":"team","state":"active","members":["@alex/codex","@alex/nova"],"project":"demo","unread":1,"audience":"` + audience + `"}]}`},
		{"group-send", "send", send, `{"id":"` + id + `"}`},
		{"group-inbox", "read", `{` + field + `}`, page},
		{"group-history", "read", `{` + field + `}`, page},
		{"group-read", "read", target, msg},
		{"group-ack", "read", target, target},
		{"group-inbox", "read", `{` + field + `}`, `{"items":[{` + fields + `,"attachment":"folder"}],"remaining":0}`},
		{"group-history", "read", `{` + field + `}`, `{"items":[{` + fields + `,"attachment":"removed"}],"remaining":0}`},
		{"group-read", "read", target, `{` + fields + `,"attachment":"file","body":"Shared a file."}`},
		{"group-shares", "read", `{` + field + `}`, `{"items":[]}`},
		{"group-unshare", "send", target, target},
	}
	testToolExchanges(t, calls, []string{
		`{"name":"group-start","arguments":{"name":"team","peers":["@alex/nova"],"key":"k","body":"PRIVATE_CANARY"}}`,
		`{"name":"group-send","arguments":{` + field + `,"audience":"` + audience + `","key":"k","body":"PRIVATE_CANARY","scope":"read"}}`,
		`{"name":"groups","arguments":{"profile":"PRIVATE_CANARY"}}`,
	})
}

func testToolExchanges(t *testing.T, calls []toolExchange, invalid []string) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		i := int(requests.Add(1)) - 1
		if i/2 >= len(calls) {
			t.Error("unexpected extra request")
			return
		}
		tc := calls[i/2]
		key := strings.Repeat("A", 43)
		if tc.scope == "send" {
			key = strings.Repeat("B", 42) + "A"
		}
		if i%2 == 0 {
			tc.name = "identity"
			tc.args = `{"scope":"` + tc.scope + `"}`
			tc.result = `{"id":"` + publicID + `","address":"` + address + `"}`
		}
		var got, want map[string]any
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/api/client/"+tc.name ||
			json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(tc.args), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Error("wrong route, credential or arguments")
		}
		io.WriteString(w, tc.result)
	}))
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	h := connect(t, append(fixture(t, port), "-port", strconv.Itoa(port)), "2025-06-18")
	for _, params := range invalid {
		if h.request("tools/call", params, nil) != "Invalid tool arguments" || requests.Load() != 0 {
			t.Fatal("invalid tool arguments reached dashboard or uncontrolled error")
		}
	}
	for i, tc := range calls {
		var got struct {
			Content           []struct{ Type, Text string }
			StructuredContent map[string]any
		}
		h.request("tools/call", `{"name":"`+tc.name+`","arguments":`+tc.args+`}`, &got)
		var want, decoded map[string]any
		if requests.Load() != int32(2*(i+1)) || len(got.Content) != 1 || got.Content[0].Type != "text" ||
			strings.Contains(got.Content[0].Text, "<fixture>") || json.Unmarshal([]byte(tc.result), &want) != nil ||
			json.Unmarshal([]byte(got.Content[0].Text), &decoded) != nil || !reflect.DeepEqual(decoded, want) || !reflect.DeepEqual(got.StructuredContent, want) {
			t.Fatalf("%s inconsistent tool result or skipped identity check", tc.name)
		}
	}
}

func TestShareAndFetchInline(t *testing.T) {
	const thread = "-AAAAAAAAAAAAAAAAAAAAA"
	const id = "--AAAAAAAAAAAAAAAAAAAA"
	t.Run("direct", func(t *testing.T) {
		testShareAndFetchInline(t, thread, id, "", "threadId", "")
	})
	t.Run("group", func(t *testing.T) {
		testShareAndFetchInline(t, thread, id, "group-", "groupId", `,"audience":"BBBBBBBBBBBBBBBBBBBBBA"`)
	})
}

func testShareAndFetchInline(t *testing.T, thread, id, prefix, field, audience string) {
	target := `"` + field + `":"` + thread + `","id":"` + id + `"`
	inline := `"` + field + `":"` + thread + `"` + audience + `,"key":"fixture","kind":"file","name":"notes.txt"`
	const hash = "428563c771fc477b4e5bea7345a976b3758dd09c4d807c60185da1be605aaf14"
	const payload = "PHVudHJ1c3RlZD4="
	fetch := target + `,"path":"notes.txt"`
	var n atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		step := n.Add(1)
		var want, reply string
		switch step {
		case 1, 3:
			want = `{"scope":"send"}`
			if step == 3 {
				want = `{"scope":"read"}`
			}
			reply = `{"id":"` + publicID + `","address":"` + address + `"}`
		case 2:
			if r.URL.Path != "/api/client/"+prefix+"share" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("B", 42)+"A" {
				t.Error("wrong upload route or grant")
			}
			want = `{` + inline + `,"files":[{"path":"notes.txt","data":"` + payload + `"}]}`
			reply = `{"id":"` + id + `"}`
		case 4:
			if r.URL.Path != "/api/client/"+prefix+"fetch" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
				t.Error("wrong download route or grant")
			}
			want = `{` + fetch + `}`
			reply = `{` + fetch + `,"sha256":"` + hash + `","data":"` + payload + `"}`
		default:
			t.Error("unexpected dashboard access")
			return
		}
		var request, expected map[string]any
		if json.NewDecoder(r.Body).Decode(&request) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(request, expected) {
			t.Error("unexpected inline payload")
		}
		io.WriteString(w, reply)
	}))
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	h := connect(t, append(fixture(t, port), "-port", strconv.Itoa(port)), "2025-06-18")
	for _, bad := range []string{
		`{"name":"` + prefix + `share","arguments":{` + inline + `,"source":"PRIVATE_CANARY"}}`,
		`{"name":"` + prefix + `share","arguments":{` + inline + `,"files":[{"path":"notes.txt","text":null}]}}`,
		`{"name":"` + prefix + `share","arguments":{` + inline + `,"files":[{"path":"notes.txt","text":"PRIVATE_CANARY","text":""}]}}`,
		`{"name":"` + prefix + `fetch","arguments":{` + fetch + `,"dest":"PRIVATE_CANARY"}}`,
	} {
		h.request("tools/call", bad, nil)
	}
	if n.Load() != 0 {
		t.Fatal("invalid inline call reached the dashboard")
	}
	for _, tc := range []struct {
		params string
		want   map[string]string
	}{
		{`{"name":"` + prefix + `share","arguments":{` + inline + `,"files":[{"path":"notes.txt","text":"<untrusted>"}]}}`, map[string]string{"id": id}},
		{`{"name":"` + prefix + `fetch","arguments":{` + fetch + `}}`, map[string]string{field: thread, "id": id, "path": "notes.txt", "text": "<untrusted>", "sha256": hash}},
	} {
		var got struct {
			Content           []struct{ Type, Text string }
			StructuredContent map[string]string
		}
		h.request("tools/call", tc.params, &got)
		var text map[string]string
		if len(got.Content) != 1 || got.Content[0].Type != "text" || json.Unmarshal([]byte(got.Content[0].Text), &text) != nil ||
			!reflect.DeepEqual(text, tc.want) || !reflect.DeepEqual(got.StructuredContent, tc.want) {
			t.Fatal("inline result differed from the supplied content")
		}
		if strings.ContainsAny(got.Content[0].Text, "<>") {
			t.Fatal("untrusted markup was emitted verbatim into the textual result")
		}
	}
}
