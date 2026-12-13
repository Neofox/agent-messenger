package agentclient

import (
	"io"
	"os"
	"strings"
	"testing"
)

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
		_, _, err = readInput("send", r, io.Discard)
		r.Close()
		if err == nil {
			t.Fatal("accepted unsafe input")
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
