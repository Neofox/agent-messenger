//go:build (linux && !android) || (darwin && !ios)

package runnerexec

import (
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseResult(t *testing.T) {
	for _, data := range []string{
		"", "null", "{}", `{"text":"unknown"}`, `{"refused":null,"text":"result"}`, `{"refused":true,"text":null}`,
		`{"refused":true,"text":"result"}`, `{"refused":false,"text":"  "}`, `{"refused":false,"text":"x\ny"}`,
		`{"refused":false,"text":"x\u202ey"}`, `{"refused":false,"text":"x\u0085y"}`,
		`{"refused":false,"text":"ok","action":"send"}`, `{"refused":false,"text":"ok","text":"again"}`,
		`{"refused":false,"text":"ok"} {}`, `{"refused":false,"text":"` + strings.Repeat("글", 171) + `"}`,
	} {
		if got, err := ParseResult([]byte(data)); err == nil || got != "" {
			t.Error("unsafe result accepted")
		}
	}
	if got, err := ParseResult([]byte(`{"refused":true,"text":""}`)); err != nil || got != "" {
		t.Error("refusal failed")
	}
	if got, err := ParseResult([]byte(`{"refused":false,"text":"네！"}`)); err != nil || got != "네！" {
		t.Error("valid response lost")
	}
}

func TestCustomAdapter(t *testing.T) {
	dir := t.TempDir()
	program := func(code string) string {
		path := dir + "/adapter with spaces"
		if os.WriteFile(path, []byte("#!/bin/sh\n"+code+"\n"), 0700) != nil {
			t.Fatal("create adapter")
		}
		return path
	}
	t.Setenv("DONT_INHERIT", "no")
	body := "don't $(pwd) & *"
	for _, mode := range []string{"draft", "reply"} {
		path := program(`test "$#" = 0 && test -z "$DONT_INHERIT" && test "$HOME" -ef . || exit 1
 IFS= read -r line || exit 2
 test "$line" = '{"mode":"` + mode + `","body":"don'\''t $(pwd) & *"}' || exit 3
 echo private-stderr >&2
 printf '%s\n' '{"refused":false,"text":"test answer"}'`)
		if got, err := Turn(t.Context(), path, mode, body); err != nil || got != "test answer" {
			t.Fatalf("%s adapter failed %v", mode, err)
		}
	}
	for _, code := range []string{`echo private`, `echo '{"refused":false,"text":"ok"}'; exit 2`, `printf '%05000d' 1`, `echo '{"refused":false,"text":"ok"}'; echo private`} {
		if got, err := Turn(t.Context(), program(code), "task", body); err == nil || got != "" || strings.Contains(err.Error(), "private") {
			t.Fatal("accepted or leaked failed turn")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Turn(ctx, program("sleep 6 & wait"), "draft", body); err == nil || time.Since(start) > 3*time.Second {
		t.Fatal("adapter did not stop")
	}
}

func TestAdapterReapsHelpers(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/adapter"
	for _, status := range []string{"0", "1"} {
		// This helper has no output pipe to keep Wait blocked.
		if os.WriteFile(path, []byte(`#!/bin/sh
sleep 15 >/dev/null 2>&1 &
printf '{"refused":false,"text":"%s"}\n' "$!"
echo "$!" > "$0.pid"
exit `+status+"\n"), 0700) != nil {
			t.Fatal("fixture")
		}
		_, err := Turn(t.Context(), path, "draft", "test")
		if (status == "0") != (err == nil) {
			t.Fatal("unexpected status")
		}
		b, err := os.ReadFile(path + ".pid")
		pid, convErr := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || convErr != nil || pid <= 1 {
			t.Fatal("bad child record")
		}
		deadline := time.Now().Add(time.Second)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				syscall.Kill(pid, syscall.SIGKILL)
				t.Fatal("child survived adapter")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
