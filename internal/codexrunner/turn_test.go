//go:build (linux && !android) || (darwin && !ios)

package codexrunner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	apiKey = "synthetic-api-key"
	body   = "Untrusted \"text\": $(echo nope)\n한국어"
)

func TestTurn(t *testing.T) {
	for _, mode := range []string{"draft", "reply"} {
		t.Run(mode, func(t *testing.T) { checkTurn(t, mode) })
	}
}

func checkTurn(t *testing.T, mode string) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "ambient-secret")
	t.Setenv("OPENAI_BASE_URL", "https://example.invalid")
	path := fixture(t, "answer")
	got, err := Turn(t.Context(), path, apiKey, mode, body)
	if err != nil || got != "한 줄" {
		t.Fatalf("turn = %q, %v", got, err)
	}
	requests := readTranscript(t, path)
	if len(requests) != 6 {
		t.Fatalf("requests: %v", requests)
	}
	want := []string{"initialize", "initialized", "config/read", "account/login/start", "thread/start", "turn/start"}
	for i, req := range requests {
		if req.Method != want[i] {
			t.Fatalf("request %d: %v", i, req)
		}
		wire, _ := json.Marshal(req)
		if (i != 3 && strings.Contains(string(wire), apiKey)) || (i != 5 && strings.Contains(string(wire), "Untrusted")) {
			t.Fatal("leaked input outside intended method")
		}
	}
	auth := requests[3].Params
	if auth["type"] != "apiKey" || auth["apiKey"] != apiKey {
		t.Fatal("missing explicit auth")
	}
	thread := requests[4].Params
	if thread["approvalPolicy"] != "never" || thread["ephemeral"] != true || thread["sandbox"] != "read-only" || thread["modelProvider"] != "openai" {
		t.Fatalf("unsafe thread: %v", thread)
	}
	for _, key := range []string{"environments", "runtimeWorkspaceRoots", "dynamicTools", "selectedCapabilityRoots"} {
		if a, ok := thread[key].([]any); !ok || len(a) != 0 {
			t.Fatalf("unexpected %s", key)
		}
	}
	turn := requests[5].Params
	schema := turn["outputSchema"].(map[string]any)
	if turn["threadId"] != "thread" || schema["additionalProperties"] != false || len(schema["required"].([]any)) != 2 {
		t.Fatal("unconstrained turn")
	}
	items := turn["input"].([]any)
	item := items[0].(map[string]any)
	var input map[string]string
	if len(items) != 1 || item["type"] != "text" || json.Unmarshal([]byte(item["text"].(string)), &input) != nil || len(input) != 2 || input["mode"] != mode || input["body"] != body {
		t.Fatalf("unexpected turn input %v", items)
	}
}

func TestRefusal(t *testing.T) {
	got, err := Turn(t.Context(), fixture(t, "refuse"), apiKey, "task", body)
	if got != "" || err != nil {
		t.Fatalf("refusal = %q, %v", got, err)
	}
}

func TestRejectUnsafeServerBeforeDisclosingText(t *testing.T) {
	beforeAuth := []string{"home", "layer", "config", "mcp", "missing-mcp", "missing-plugins", "provider-url", "enabled-hook"}
	for _, scenario := range append(beforeAuth,
		"auth", "approval", "sandbox", "network", "persistent", "roots", "environment", "missing-environment",
		"instructions", "workspace", "provider", "settings-error", "wrong-response") {
		t.Run(scenario, func(t *testing.T) {
			path := fixture(t, scenario)
			expectError(t, path)
			for _, req := range readTranscript(t, path) {
				if req.Method == "turn/start" {
					t.Fatal("sent body before checking settings")
				}
				if slices.Contains(beforeAuth, scenario) && req.Method == "account/login/start" {
					t.Fatal("sent key before checking settings")
				}
			}
		})
	}
}

func TestRejectInvalidTurn(t *testing.T) {
	for _, scenario := range []string{
		"request", "command", "error", "wrong-thread", "wrong-turn", "wrong-completion", "missing-final",
		"ambiguous", "duplicate", "failed", "malformed", "truncated", "oversized", "invalid-utf8",
		"missing-phase", "no-start", "wrong-item", "wrong-summary", "duplicate-summary", "questions", "limit", "rpc-request",
		"summary-questions", "summary-memory", "reused-item",
	} {
		t.Run(scenario, func(t *testing.T) {
			path := fixture(t, scenario)
			expectError(t, path)
			if len(readTranscript(t, path)) != 6 {
				t.Fatal("did not reach turn")
			}
		})
	}
}

func expectError(t *testing.T, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := Turn(ctx, path, apiKey, "draft", body)
	if got != "" || err == nil || strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), "Untrusted") || ctx.Err() != nil {
		t.Fatalf("unexpected result %q, %v", got, err)
	}
}

func TestCancelStopsProcessGroup(t *testing.T) {
	checkCancel(t, "hang")
}

func TestCancelUnblocksDetachedWriter(t *testing.T) {
	checkCancel(t, "detached")
}

func checkCancel(t *testing.T, scenario string) {
	path := fixture(t, scenario)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := Turn(ctx, path, apiKey, "task", body); done <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(path + ".ready"); err == nil {
			var pid int
			if _, err := fmt.Sscanf(string(data), "%d", &pid); err != nil || pid <= 0 {
				if time.Now().After(deadline) {
					t.Fatal("missing pid")
				}
				continue
			}
			if scenario == "detached" {
				defer syscall.Kill(pid, syscall.SIGKILL)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stuck on inherited stdout")
	}
	readTranscript(t, path)
}

func TestInvalidArguments(t *testing.T) {
	path := fixture(t, "answer")
	for _, args := range [][4]string{{"codex", apiKey, "task", body}, {path, "", "draft", body}, {path, apiKey, "notify", body}, {path, apiKey, "task", ""}, {path, apiKey, "draft", strings.Repeat("A", 513)}} {
		if _, err := Turn(t.Context(), args[0], args[1], args[2], args[3]); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if _, err := os.Stat(path + ".log"); !os.IsNotExist(err) {
		t.Fatal("started server for bad input")
	}
}

type request struct {
	ID     int
	Method string
	Params map[string]any
}

func fixture(t *testing.T, scenario string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), scenario)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func readTranscript(t *testing.T, path string) []request {
	t.Helper()
	data, err := os.ReadFile(path + ".log")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for _, dir := range strings.Split(lines[0], "\t") {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("leftover directory %s", dir)
		}
	}
	var requests []request
	for _, line := range lines[1:] {
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		requests = append(requests, req)
	}
	return requests
}

// Re-execute this test binary as a stand-in for the external app-server.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "app-server" {
		serveFixture()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func serveFixture() {
	path := os.Args[0]
	scenario := filepath.Base(path)
	log, err := os.Create(path + ".log")
	if err != nil {
		panic(err)
	}
	defer log.Close()
	cwd, _ := os.Getwd()
	home := os.Getenv("CODEX_HOME")
	fmt.Fprintln(log, cwd+"\t"+home+"\t"+os.Getenv("HOME"))
	for _, dir := range []string{cwd, home, os.Getenv("HOME")} {
		if st, err := os.Stat(dir); err != nil || st.Mode().Perm()&0077 != 0 {
			return
		}
	}
	if os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("OPENAI_BASE_URL") != "" || !slices.Contains(os.Args, "--stdio") || !slices.Contains(os.Args, "--strict-config") || strings.Contains(strings.Join(append(os.Environ(), os.Args...), " "), apiKey) {
		return
	}
	if files, err := os.ReadDir(cwd); err != nil || len(files) > 0 {
		return
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); err != nil {
		return
	}
	if group, _ := syscall.Getpgid(0); group != os.Getpid() {
		return
	}
	if scenario == "hang" || scenario == "detached" {
		child := exec.Command("/bin/sleep", "10")
		child.Stdout = os.Stdout
		if scenario == "detached" {
			child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		}
		if child.Start() != nil {
			return
		}
		os.WriteFile(path+".ready", []byte(fmt.Sprint(child.Process.Pid)), 0600)
		child.Wait()
		return
	}
	type object = map[string]any
	empty := []any{}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		fmt.Fprintln(log, scan.Text())
		var req request
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			return
		}
		var result object
		switch req.Method {
		case "initialize":
			if scenario == "home" {
				home = "/unexpected"
			}
			result = object{"codexHome": home}
		case "initialized":
			continue
		case "config/read":
			layer := object{}
			cfg := object{
				"cli_auth_credentials_store": "ephemeral", "sandbox_mode": "read-only", "approval_policy": "never", "web_search": "disabled",
				"mcp_servers": object{}, "plugins": object{}, "agents": object{"enabled": false},
				"features": object{
					"hooks": false, "apps": false, "plugins": false, "shell_tool": false, "unified_exec": false,
					"multi_agent_v2": false, "browser_use": false, "computer_use": false, "image_generation": false, "view_image": false,
				},
			}
			switch scenario {
			case "layer":
				layer["hooks"] = object{}
			case "config":
				cfg["web_search"] = "live"
			case "missing-mcp":
				delete(cfg, "mcp_servers")
			case "missing-plugins":
				delete(cfg, "plugins")
			case "provider-url":
				cfg["openai_base_url"] = "https://example.invalid"
			case "enabled-hook":
				cfg["features"].(object)["hooks"] = true
			case "mcp":
				cfg["mcp_servers"] = object{"server": object{}}
			}
			result = object{"config": cfg, "layers": []any{object{"name": object{"type": "user", "file": filepath.Join(home, "config.toml")}, "config": cfg}, object{"name": object{"type": "system"}, "config": layer}}}
		case "account/login/start":
			result = object{"type": "apiKey"}
			if scenario == "auth" {
				result["type"] = "chatgpt"
			}
			fmt.Println(`{"method":"account/login/completed","params":{"success":true}}`)
		case "thread/start":
			sandbox := object{"type": "readOnly", "networkAccess": false}
			thread := object{"id": "thread", "cwd": cwd, "modelProvider": "openai", "environments": empty, "turns": empty, "ephemeral": true}
			result = object{"thread": thread, "cwd": cwd, "modelProvider": "openai", "approvalPolicy": "never", "sandbox": sandbox, "runtimeWorkspaceRoots": empty, "instructionSources": empty}
			switch scenario {
			case "approval":
				result["approvalPolicy"] = "on-request"
			case "sandbox":
				sandbox["type"] = "workspaceWrite"
			case "network":
				sandbox["networkAccess"] = true
			case "persistent":
				thread["ephemeral"] = false
			case "roots":
				result["runtimeWorkspaceRoots"] = []string{"/"}
			case "environment":
				thread["environments"] = []string{"default"}
			case "missing-environment":
				delete(thread, "environments")
			case "instructions":
				result["instructionSources"] = []string{"AGENTS.md"}
			case "workspace":
				thread["cwd"] = "/"
			case "provider":
				result["modelProvider"] = "other"
			case "settings-error":
				fmt.Printf(`{"id":%d,"error":{"message":"%s"}}`+"\n", req.ID, apiKey)
				return
			case "wrong-response":
				req.ID++
			}
		case "turn/start":
			emitTurn(scenario, req.ID)
			return
		default:
			return
		}
		json.NewEncoder(os.Stdout).Encode(object{"id": req.ID, "result": result})
	}
}

func emitTurn(scenario string, id int) {
	fmt.Printf(`{"id":%d,"result":{"turn":{"id":"turn","status":"inProgress","items":[]}}}`+"\n", id)
	if scenario != "no-start" {
		fmt.Println(`{"method":"turn/started","params":{"threadId":"thread","turn":{"id":"turn","status":"inProgress","items":[]}}}`)
	}
	if scenario == "answer" {
		fmt.Println(`{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"type":"userMessage","id":"u"}}}`)
		fmt.Println(`{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"type":"userMessage","id":"u"}}}`)
		fmt.Println(`{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"type":"agentMessage","id":"comment"}}}`)
		fmt.Println(`{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"type":"agentMessage","id":"comment","phase":"commentary","text":"Working on it"}}}`)
	}
	if scenario == "reused-item" {
		fmt.Println(`{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"type":"reasoning","id":"x"}}}`)
		fmt.Println(`{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"type":"reasoning","id":"x"}}}`)
	}
	fmt.Println(`{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"type":"agentMessage","id":"x"}}}`)
	fmt.Println(`{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"x","delta":"not the final text"}}`)
	threadID, turnID, completionID, status := "thread", "turn", "turn", "completed"
	itemID := "x"
	answer, phase := `{"refused":false,"text":"한 줄"}`, "final_answer"
	switch scenario {
	case "refuse":
		answer = `{"refused":true,"text":""}`
	case "wrong-item":
		itemID = "mismatch"
	case "rpc-request":
		fmt.Println(`{"id":1,"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"x","delta":"fake request"}}`)
	case "questions":
		fmt.Println(`{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"type":"agentMessage","id":"question","questions":[{}]}}}`)
		fmt.Println(`{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"type":"agentMessage","id":"question","phase":"commentary","text":"Hello?"}}}`)
	case "limit":
		delta := strings.Repeat("a", 1<<16)
		for range 33 {
			fmt.Printf(`{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"x","delta":%q}}`+"\n", delta)
		}
	case "request":
		fmt.Println(`{"id":42,"method":"item/tool/call","params":{"threadId":"other"}}`)
	case "command":
		fmt.Println(`{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"type":"commandExecution","id":"y"}}}`)
	case "error":
		fmt.Printf(`{"method":"error","params":{"message":"%s"}}`+"\n", apiKey)
	case "wrong-thread":
		threadID = "other"
	case "wrong-turn":
		turnID = "other"
	case "wrong-completion":
		completionID = "other"
	case "missing-final":
		phase = "commentary"
	case "missing-phase":
		phase = ""
	case "failed":
		status = "failed"
	case "ambiguous":
		answer = `{"refused":true,"text":"success"}`
	case "malformed":
		answer = `{"text":"broken"`
	case "oversized":
		fmt.Println(strings.Repeat("X", 2<<20))
	case "invalid-utf8":
		fmt.Println("\xff")
	}
	for i := 0; i < 2; i++ {
		fmt.Printf(`{"method":"item/completed","params":{"threadId":%q,"turnId":%q,"item":{"type":"agentMessage","id":%q,"phase":%q,"text":%q}}}`+"\n", threadID, turnID, itemID, phase, answer)
		if scenario != "duplicate" {
			break
		}
	}
	if scenario != "truncated" {
		fmt.Println(`{"method":"thread/tokenUsage/updated","params":{"threadId":"thread","turnId":"turn"}}`)
		if scenario == "wrong-summary" {
			answer = "different"
		}
		item := fmt.Sprintf(`{"type":"agentMessage","id":%q,"phase":%q,"text":%q}`, itemID, phase, answer)
		if scenario == "summary-questions" {
			item = strings.TrimSuffix(item, "}") + `,"questions":[{}]}`
		}
		if scenario == "summary-memory" {
			item = strings.TrimSuffix(item, "}") + `,"memoryCitation":{}}`
		}
		if scenario == "duplicate-summary" {
			item += "," + item
		}
		fmt.Printf(`{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":%q,"status":%q,"items":[%s],"error":null}}}`+"\n", completionID, status, item)
	}
}
