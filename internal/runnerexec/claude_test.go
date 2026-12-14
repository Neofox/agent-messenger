//go:build (linux && !android) || (darwin && !ios)

package runnerexec

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const claudeSuccess = `{"type":"result","subtype":"success","is_error":false,"num_turns":1,"stop_reason":"end_turn","permission_denials":[],"terminal_reason":"completed","api_error_status":null,"usage":{"server_tool_use":{"web_search_requests":0,"web_fetch_requests":0}},"subagent_stats":{"spawned":0},"safety_stops":0,"result":"{\"refused\":false,\"text\":\"네！\"}"}`

func claudeFixture(t *testing.T, code string) string {
	t.Helper()
	path := t.TempDir() + "/claude fixture"
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+code+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkClaudeCleanup(t *testing.T, path string) {
	t.Helper()
	home, err := os.ReadFile(path + ".home")
	if err != nil || len(home) == 0 {
		t.Fatal("missing private home record")
	}
	if _, err := os.Lstat(string(home)); !os.IsNotExist(err) {
		t.Fatal("private home survived turn")
	}
}

func TestClaudeTurn(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CONFIG_DIR", "OPENAI_API_KEY", "DONT_INHERIT"} {
		t.Setenv(name, "ambient")
	}
	path := claudeFixture(t, `
test "$PATH" = /usr/bin:/bin
test "$ANTHROPIC_API_KEY" = synthetic-key
test -z "${ANTHROPIC_AUTH_TOKEN-}${ANTHROPIC_BASE_URL-}${CLAUDE_CODE_OAUTH_TOKEN-}${OPENAI_API_KEY-}${DONT_INHERIT-}"
test "$CLAUDE_CODE_DISABLE_ATTACHMENTS" = 1
test "$CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC" = 1
test "$CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL" = 1
test -z "$(ls -A)"
for dir in "$PWD" "$TMPDIR" "$CLAUDE_CONFIG_DIR"; do
    test -d "$dir"
    test "$dir/.." -ef "$HOME"
done
test ! . -ef "$TMPDIR"
test ! . -ef "$CLAUDE_CONFIG_DIR"
test ! "$TMPDIR" -ef "$CLAUDE_CONFIG_DIR"
printf %s "$HOME" > "$0.home"
printf '%s\0' "$@" > "$0.args"
cat > "$0.input"
echo 'discard diagnostic' >&2
printf %s '`+claudeSuccess+`'`)
	var prompt string
	for _, tc := range []struct{ mode, body, input string }{
		{"draft", "don't $(pwd) @fixture\n\"quoted\"", `{"mode":"draft","body":"don't $(pwd) @fixture\n\"quoted\""}`},
		{"reply", "Did it work?", `{"mode":"reply","body":"Did it work?"}`},
		{"task", "/help", `{"mode":"task","body":"/help"}`},
	} {
		got, err := ClaudeTurn(t.Context(), path, "synthetic-key", tc.mode, tc.body)
		if err != nil || got != "네！" {
			t.Fatalf("%s turn failed: %v", tc.mode, err)
		}
		checkClaudeCleanup(t, path)
		if input, err := os.ReadFile(path + ".input"); err != nil || string(input) != tc.input+"\n" {
			t.Fatal("input must be only mode and unexpanded body on stdin")
		}
		args, err := os.ReadFile(path + ".args")
		argv := strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
		flags := []string{"--bare", "-p", "--restricted", "--tools", "", "--strict-mcp-config",
			"--disable-slash-commands", "--no-session-persistence", "--permission-mode", "dontAsk",
			"--max-turns", "1", "--output-format", "json", "--system-prompt"}
		if err != nil || len(argv) != len(flags)+1 || !slices.Equal(argv[:len(flags)], flags) {
			t.Fatal("unexpected invocation")
		}
		system := argv[len(flags)]
		if system == "" || strings.Contains(system, "synthetic-key") || (prompt != "" && prompt != system) {
			t.Fatal("expected fixed instructions without user content or credentials")
		}
		prompt = system
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "ambient" {
		t.Fatal("parent environment changed")
	}
}

func TestClaudeRejectsInvalidInputBeforeLaunch(t *testing.T) {
	path := claudeFixture(t, `touch "$0.started"`)
	for _, tc := range []struct{ key, mode, body string }{
		{"", "task", "note"}, {"bad key", "draft", "note"}, {"bad\nkey", "task", "note"},
		{"unprintable\x7f", "draft", "note"}, {strings.Repeat("x", 4097), "draft", "note"},
		{"key", "notify", "note"}, {"key", "draft", " "}, {"key", "task", strings.Repeat("x", 513)},
	} {
		if got, err := ClaudeTurn(t.Context(), path, tc.key, tc.mode, tc.body); err == nil || got != "" {
			t.Fatal("invalid input accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := ClaudeTurn(ctx, path, "key", "task", "note"); err == nil || got != "" {
		t.Fatal("pre-canceled turn accepted")
	}
	if _, err := os.Stat(path + ".started"); !os.IsNotExist(err) {
		t.Fatal("unexpected launch")
	}
}

func TestClaudeTimeout(t *testing.T) {
	path := claudeFixture(t, `printf %s "$HOME" > "$0.home"
printf %s '`+claudeSuccess+`'
sleep 15 & wait`)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if got, err := ClaudeTurn(ctx, path, "key", "task", "note"); err == nil || got != "" || time.Since(start) > 3*time.Second {
		t.Fatal("timed out turn released an answer or did not stop")
	}
	checkClaudeCleanup(t, path)
}

func TestParseClaudeResult(t *testing.T) {
	const text = `"{\"refused\":false,\"text\":\"네！\"}"`
	for _, tc := range []struct{ name, old, replacement string }{
		{"type", `"type":"result"`, `"type":"tool_result"`},
		{"subtype", `"subtype":"success"`, `"subtype":"error_max_turns"`},
		{"error", `"is_error":false`, `"is_error":true`},
		{"missing error", `"is_error":false,`, ""},
		{"null error", `"is_error":false`, `"is_error":null`},
		{"turn count", `"num_turns":1`, `"num_turns":2`},
		{"truncation", `"end_turn"`, `"max_tokens"`},
		{"missing stop", `"stop_reason":"end_turn",`, ""},
		{"missing terminal", `"terminal_reason":"completed",`, ""},
		{"terminal", `"completed"`, `"interrupted"`},
		{"denied", `"permission_denials":[]`, `"permission_denials":[{"tool_name":"Bash"}]`},
		{"missing denials", `"permission_denials":[],`, ""},
		{"null denials", `"permission_denials":[]`, `"permission_denials":null`},
		{"safety stop", `"safety_stops":0`, `"safety_stops":1`},
		{"api error", `"api_error_status":null`, `"api_error_status":429`},
		{"search", `"web_search_requests":0`, `"web_search_requests":1`},
		{"fetch", `"web_fetch_requests":0`, `"web_fetch_requests":1`},
		{"null usage", `"web_fetch_requests":0`, `"web_fetch_requests":null`},
		{"other tool", `"web_fetch_requests":0`, `"web_fetch_requests":0,"other":1`},
		{"missing usage", `"web_fetch_requests":0`, `"other":0`},
		{"subagent", `"spawned":0`, `"spawned":1`},
		{"denied before spawn", `"spawned":0`, `"spawned":0,"requested":{"foreground":1},"refused":{"depth_limit":1}`},
		{"request only", `"spawned":0`, `"spawned":0,"requested":{"background":1}`},
		{"refusal only", `"spawned":0`, `"spawned":0,"refused":{"budget":1}`},
		{"null requests", `"spawned":0`, `"spawned":0,"requested":null`},
		{"null counter", `"spawned":0`, `"spawned":0,"requested":{"foreground":null}`},
		{"malformed refusal", `"spawned":0`, `"spawned":0,"refused":{"depth_limit":"0"}`},
		{"missing subagent", `"spawned":0`, ""},
		{"structured output", "{", `{"structured_output":{},`},
		{"null structured output", "{", `{"structured_output":null,`},
		{"tool output", "{", `{"tool_result":"private",`},
		{"queued turn", "{", `{"queued_turn_count":1,`},
		{"second result", "{", `{"result_index":1,`},
		{"model tool", "{", `{"modelUsage":{"test":{"webSearchRequests":1}},`},
		{"null model usage", "{", `{"modelUsage":null,`},
		{"null model", "{", `{"modelUsage":{"test":null},`},
		{"null search", "{", `{"modelUsage":{"test":{"webSearchRequests":null}},`},
		{"null fetch", "{", `{"modelUsage":{"test":{"webSearchRequests":0,"webFetchRequests":null}},`},
		{"model fetch", "{", `{"modelUsage":{"test":{"webSearchRequests":0,"webFetchRequests":1}},`},
		{"duplicate key", "{", `{"is_error":true,`},
		{"trailing output", claudeSuccess, claudeSuccess + "\n{}"},
		{"missing result", `,"result":` + text, ""},
		{"structured result", text, `{"refused":false,"text":"ok"}`},
		{"plain text", text, `"ok"`},
		{"refused answer", text, `"{\"refused\":true,\"text\":\"hidden\"}"`},
		{"extra field", text, `"{\"refused\":false,\"text\":\"ok\",\"send\":true}"`},
		{"oversized result", text, `"` + strings.Repeat(" ", 4096) + text[1:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Replace(claudeSuccess, tc.old, tc.replacement, 1)
			if got, err := parseClaudeResult([]byte(input)); err != errAdapter || got != "" {
				t.Fatal("invalid envelope released an answer or leaked details")
			}
		})
	}
	refusal := strings.Replace(claudeSuccess, text, `"{\"refused\":true,\"text\":\"\"}"`, 1)
	if got, err := parseClaudeResult([]byte(refusal)); err != nil || got != "" {
		t.Fatal("explicit refusal lost")
	}
}

func TestClaudeNativeResult(t *testing.T) {
	const response = `{
		"type":"result","subtype":"success","is_error":false,"num_turns":1,
		"stop_reason":"end_turn","permission_denials":[],"terminal_reason":"completed",
		"api_error_status":null,"safety_stops":0,"queued_turn_count":0,"result_index":0,
		"usage":{"input_tokens":32,"output_tokens":10,"iterations":[],
			"server_tool_use":{"web_search_requests":0,"web_fetch_requests":0}},
		"modelUsage":{"test":{"inputTokens":32,"outputTokens":10,"webSearchRequests":0}},
		"subagent_stats":{"spawned":0,"requested":{"background":0,"foreground":0,"unset":0},
			"started_in_background":0,"max_depth":0,"spawned_by_subagents":0,"completed":0,"failed":0,
			"killed":{"parent":0,"user":0,"system":0},"by_type":{},
			"refused":{"depth_limit":0,"concurrency_limit":0,"budget":0}},
		"duration_ms":23,"duration_api_ms":6,"ttft_ms":3,"total_cost_usd":0,
		"uuid":"fixture","session_id":"test","fast_mode_state":"off",
		"result":"{\"refused\":false,\"text\":\"Test draft\"}"
	}`
	if got, err := parseClaudeResult([]byte(response)); err != nil || got != "Test draft" {
		t.Fatal("valid result with CLI metadata lost")
	}
}

func TestAdapterOutputLimits(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		limit        int
		run          func(context.Context, string, string, string) (string, error)
	}{
		{"custom", `{"refused":false,"text":"네！"}`, 4096, Turn},
		{"claude", claudeSuccess, 64 << 10, func(ctx context.Context, path, mode, body string) (string, error) {
			return ClaudeTurn(ctx, path, "key", mode, body)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := tc.output + strings.Repeat(" ", tc.limit-len(tc.output))
			path := claudeFixture(t, "printf %s '"+output+"'")
			if got, err := tc.run(t.Context(), path, "draft", "note"); err != nil || got != "네！" {
				t.Fatal("valid output at limit lost")
			}
			path = claudeFixture(t, "printf %s '"+output+" '")
			if got, err := tc.run(t.Context(), path, "draft", "note"); err != errAdapter || got != "" {
				t.Fatal("oversized output accepted")
			}
		})
	}
}

func TestClaudeFailedProcess(t *testing.T) {
	path := claudeFixture(t, `printf %s "$HOME" > "$0.home"
printf %s '`+claudeSuccess+`'
echo "$ANTHROPIC_API_KEY" >&2
exit 1`)
	if got, err := ClaudeTurn(t.Context(), path, "synthetic", "draft", "note"); err != errAdapter || got != "" {
		t.Fatal("failed process released an answer or leaked details")
	}
	checkClaudeCleanup(t, path)
}
