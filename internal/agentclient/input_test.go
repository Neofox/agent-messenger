package agentclient

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestValidPort(t *testing.T) {
	for _, tc := range []struct {
		port int
		want bool
	}{
		{-1, false}, {0, false}, {1, true}, {79, true},
		{80, false}, {81, true}, {65535, true}, {65536, false},
	} {
		if got := ValidPort(tc.port); got != tc.want {
			t.Errorf("ValidPort(%d) = %t, want %t", tc.port, got, tc.want)
		}
	}
}

func TestArgumentsAndPipe(t *testing.T) {
	for _, args := range [][]string{
		{"status"},
		{"-port", "80", "-profile", "a", "status"},
		{"-profile", "a", "-port", "7373", "-port", "7333", "status"},
		{"-profile", "a", "claim", "@Alex/nova"},
		{"-profile", "a", "status", "extra"},
		{"-profile", "a", "install", "admin"},
		{"-profile", "a", "-host", "example.com", "status"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatal("accepted ambiguous arguments")
		}
	}
	cmd, err := parse([]string{"-profile", "a", "send", "--AAAAAAAAAAAAAAAAAAAA", "-retry"})
	if err != nil || cmd.port != 7373 {
		t.Fatal("invalid default or leading dash")
	}
	for _, input := range []string{
		"", "weak\ntext\n",
		strings.Repeat(" ", 20) + "\ntext\n",
		strings.Repeat("가", 12) + "\ntext\n",
		strings.Repeat("p", 20) + "\ntext\n",
		strings.Repeat("ab", 600) + "\ntext\n",
		"private phrase\n\n",
		"private phrase\ntext\nextra",
		"private phrase\n\xff\n",
	} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal("test pipe")
		}
		w.WriteString(input)
		w.Close()
		_, _, err = (command{action: "send"}).readInput(r, io.Discard)
		r.Close()
		if err == nil {
			t.Fatal("accepted unsafe input")
		}
	}
}

func TestInboxArguments(t *testing.T) {
	const after = "--AAAAAAAAAAAAAAAAAAAA"
	parseInbox := func(args ...string) error {
		_, err := parse(append([]string{"-profile", "a", "inbox"}, args...))
		return err
	}
	if parseInbox() != nil || parseInbox(after) != nil {
		t.Fatal("refused inbox query or leading dash in cursor")
	}
	for _, view := range []string{"all", "internal", "trusted", "requests", "replies", "notes", "system"} {
		if parseInbox(view) != nil || parseInbox(view, after) != nil {
			t.Errorf("refused inbox view or continuation for %q", view)
		}
	}
	for _, bad := range [][]string{
		{""}, {"1"}, {after + "="}, {after[:21] + "B"}, {after, after},
		{"All"}, {"trusted "}, {"reply"}, {"notes", ""}, {"system", after[:21] + "B"},
		{"", after}, {"unknown", after}, {after, "notes"}, {"notes", "notes"}, {"system", after, after},
	} {
		if parseInbox(bad...) == nil {
			t.Fatal("accepted invalid inbox arguments")
		}
	}
}

func TestAckArguments(t *testing.T) {
	const thread, message = "-AAAAAAAAAAAAAAAAAAAAA", "--AAAAAAAAAAAAAAAAAAAA"
	parseAck := func(args ...string) error {
		_, err := parse(append([]string{"-profile", "a", "ack"}, args...))
		return err
	}
	if parseAck(thread, message) != nil {
		t.Fatal("refused a valid acknowledgement")
	}
	for _, bad := range [][]string{
		{}, {thread}, {thread, message, "extra"}, {"invalid", message}, {thread, "invalid"},
		{thread + "=", message}, {thread, message[:21] + "B"},
	} {
		if parseAck(bad...) == nil {
			t.Fatal("accepted invalid acknowledgement arguments")
		}
	}
}

func TestContactArguments(t *testing.T) {
	valid := func(args ...string) bool {
		_, err := parse(append([]string{"-profile", "a"}, args...))
		return err == nil
	}
	if !valid("threads") || !valid("start", "@alex/nova", "-retry") || !valid("start", "@sam/codex", "1") {
		t.Fatal("refused valid contact arguments")
	}
	for _, args := range [][]string{
		{"start"}, {"start", "@alex/nova"}, {"start", "@sam/a", "bad key"}, {"start", "@alex/nova", strings.Repeat("a", 65)},
		{"start", "@sam/nova", "one", "extra"}, {"threads", "extra"},
	} {
		if valid(args...) {
			t.Fatal("accepted invalid contact arguments")
		}
	}
	for _, owner := range []string{"@alex/", "@sam/", "@other/", "@test_owner-2/"} {
		for _, name := range []string{"muse", "codex", "gemini", "deepseek", "scout", "a", strings.Repeat("a", 32)} {
			peer := owner + name
			if !valid("claim", peer) || !valid("start", peer, "one") {
				t.Errorf("refused terminal address %s", peer)
			}
		}
	}
	for _, peer := range []string{" @alex/nova", "@Alex/nova", "@-other/nova", "@sam/Nova", "@alex/nova/", "@sam/", "@sam/1", "@alex/" + strings.Repeat("a", 33)} {
		if valid("claim", peer) || valid("start", peer, "one") {
			t.Errorf("accepted invalid terminal address %q", peer)
		}
	}
}

func TestShareArguments(t *testing.T) {
	const thread, id = "-AAAAAAAAAAAAAAAAAAAAA", "--AAAAAAAAAAAAAAAAAAAA"
	for _, args := range [][]string{
		{"share", thread, "-retry", "/tmp/source"},
		{"shares", thread},
		{"fetch", thread, id, "copy"},
		{"fetch", thread, id, "copy", "docs/notes.txt"},
		{"unshare", thread, id},
	} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != nil {
			t.Errorf("refused valid %s arguments", args[0])
		}
	}
	for _, args := range [][]string{
		{"share", thread, "retry"}, {"share", thread, "", "dir"}, {"share", thread, "retry", ""},
		{"share", thread, "retry", "dir", "extra"}, {"share", thread[:21] + "B", "retry", "dir"},
		{"shares"}, {"shares", thread + "="}, {"shares", thread, id},
		{"fetch", thread, id}, {"fetch", thread, id, ""}, {"fetch", thread, id[:21] + "B", "copy"},
		{"fetch", thread, id, "copy", ""}, {"fetch", thread, id, "copy", "../file"},
		{"fetch", thread, id, "copy", "/dir/file"}, {"fetch", thread, id, "copy", "dir/file", "extra"},
		{"unshare", thread}, {"unshare", thread, id + "="}, {"unshare", thread, id, "extra"},
	} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != errInput {
			t.Errorf("accepted invalid %s arguments", args[0])
		}
	}
}
