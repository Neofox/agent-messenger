//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"os"
	"strings"
	"testing"
)

func TestPolicyArguments(t *testing.T) {
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	base := []string{"-profile", "/home/iris.age", "-address", "@alex/iris"}
	if cfg := parse(base); cfg == nil || cfg.policy.Mode != "notify" || cfg.policy.Limit != 0 || cfg.port != 7373 {
		t.Fatal("default mode must be counts only")
	}
	for _, args := range []string{
		"-mode notify -limit 1",
		"-mode draft -thread " + id + " -adapter /opt/answer",
		"-mode draft -thread " + id + " -codex /bin/codex -limit 2",
		"-mode draft -thread " + id + " -claude /bin/claude",
		"-mode task -thread " + id + " -task " + id + " -claude /bin/claude -complete-key test",
		"-mode task -thread " + id + " -task " + id + " -adapter /opt/answer -complete-key test",
	} {
		if parse(append(base, strings.Fields(args)...)) == nil {
			t.Errorf("invalid config %q", args)
		}
	}
	for _, args := range []string{
		"-address @alex/iris", "-port 80", "-port 70000", "-limit 0", "-limit -1", "-adapter /bin/process", "-codex /opt/codex",
		"-mode draft", "-mode draft -thread " + id + " -adapter relative", "-mode draft -thread " + id + " -adapter /opt/x -codex /opt/y",
		"-claude /bin/claude", "-mode draft -thread " + id, "-mode draft -thread " + id + " -claude relative",
		"-mode draft -thread " + id + " -claude /opt/x -claude /opt/y",
		"-mode draft -thread " + id + " -claude /opt/x -adapter /opt/y",
		"-mode draft -thread " + id + " -codex /opt/x -claude /opt/y",
		"-mode draft -thread " + id + " -adapter /opt/x -complete-key bad", "-mode task -thread " + id + " -adapter /opt/x",
		"-mode task -thread " + id + " -task " + id + " -adapter /opt/x -limit 2", "-mode notify -thread " + id, "-limit 1 -limit 2", "-mode notify stray",
	} {
		if parse(append(base, strings.Fields(args)...)) != nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestModelKey(t *testing.T) {
	for input, ok := range map[string]bool{"private-key\n": true, "a\r\n": true, "\n": false, "x\ny": false, "a b": false, "\x00": false, strings.Repeat("x", 2049): false} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		w.WriteString(input)
		w.Close()
		if (readKey(r) != "") != ok {
			t.Fatal("wrong credential acceptance")
		}
		r.Close()
	}
}

func TestReplyArguments(t *testing.T) {
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	base := []string{"-profile", "/home/iris.age", "-address", "@alex/iris"}
	const reply = "-mode reply -thread " + id + " -adapter /opt/x "
	for _, tc := range []struct {
		args         string
		limit, depth int
	}{
		{reply + "-limit 1", 1, 2},
		{reply + "-limit 10 -max-depth 4", 10, 4},
		{"-mode reply -thread " + id + " -codex /opt/x -limit 2 -max-depth 1", 2, 1},
		{"-mode reply -thread " + id + " -claude /opt/x -limit 2", 2, 2},
	} {
		cfg := parse(append(base, strings.Fields(tc.args)...))
		if cfg == nil || cfg.policy.Mode != "reply" || cfg.policy.ThreadID != id || cfg.policy.Limit != tc.limit || cfg.policy.MaxDepth != tc.depth {
			t.Errorf("wrong policy for %q", tc.args)
		}
	}
	for _, args := range []string{
		reply, reply + "-max-depth 1", reply + "-limit 0", reply + "-limit 11",
		reply + "-limit 1 -max-depth 0", reply + "-limit 1 -max-depth 5",
		reply + "-limit 1 -max-depth -1", reply + "-limit 1 -max-depth 1 -max-depth 2",
		reply + "-limit 1 -task " + id, reply + "-limit 1 -complete-key key",
		"-mode reply -thread " + id + " -limit 1", "-mode reply -adapter /opt/x -limit 1",
		"-max-depth 1", "-mode draft -thread " + id + " -adapter /opt/x -max-depth 0",
		"-mode task -thread " + id + " -task " + id + " -adapter /opt/x -max-depth 1",
	} {
		if parse(append(base, strings.Fields(args)...)) != nil {
			t.Errorf("accepted %q", args)
		}
	}
}
