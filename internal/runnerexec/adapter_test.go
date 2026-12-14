//go:build (linux && !android) || (darwin && !ios)

package runnerexec

import (
	"context"
	"os"
	"strings"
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
	path := program(`test "$#" = 0 && test -z "$DONT_INHERIT" && test "$HOME" -ef . || exit 1
 IFS= read -r line || exit 2
 test "$line" = '{"mode":"draft","body":"don'\''t $(pwd) & *"}' || exit 3
 echo private-stderr >&2
 printf '%s\n' '{"refused":false,"text":"test draft"}'`)
	if got, err := Turn(t.Context(), path, "draft", body); err != nil || got != "test draft" {
		t.Fatalf("adapter failed %v", err)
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
