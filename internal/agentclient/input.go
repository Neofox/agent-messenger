package agentclient

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/inbox"
	"agent-messenger/internal/sharing"

	"golang.org/x/term"
)

var errInput = errors.New("invalid input")

type command struct {
	client
	file   string
	action string
	args   []string
	fields map[string]string
}

func validInboxArgs(action string, args map[string]string) bool {
	for name, value := range args {
		switch name {
		case "view":
			if action != "inbox" || !inbox.ValidView(value) {
				return false
			}
		case "after":
			if !clientapi.ValidID(value) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// ValidPort reports whether the local client accepts this dashboard port.
func ValidPort(port int) bool {
	return port >= 1 && port <= 65535 && port != 80
}

func parse(args []string) (command, error) {
	var cmd command
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Func("profile", "file", func(path string) error {
		if cmd.file != "" || path == "" {
			return errInput
		}
		cmd.file = path
		return nil
	})
	flags.Func("port", "port", func(s string) error {
		n, err := strconv.ParseUint(s, 10, 16)
		if err != nil || !ValidPort(int(n)) || cmd.port != 0 {
			return errInput
		}
		cmd.port = int(n)
		return nil
	})
	// Stop parsing switches at the verb. Random base64url IDs can start with '-'.
	if flags.Parse(args) != nil || cmd.file == "" || flags.NArg() == 0 {
		return command{}, errInput
	}
	if cmd.port == 0 {
		cmd.port = 7373
	}
	cmd.action = flags.Arg(0)
	cmd.args = flags.Args()[1:]
	a := cmd.args
	var valid bool
	switch cmd.action {
	case "claim":
		valid = len(a) == 1 && clientapi.ValidAddress(a[0])
	case "group-start":
		valid = len(a) >= 3 && (clientapi.GroupProposal{Name: a[0], Key: a[1], Peers: a[2:]}).Valid()
	case "group-send":
		valid = (len(a) == 3 || len(a) == 4 && clientapi.ValidID(a[3])) && clientapi.ValidID(a[0]) && clientapi.ValidID(a[1]) && clientapi.ValidRetryKey(a[2])
	case "start":
		valid = len(a) == 2 && clientapi.ValidAddress(a[0]) && clientapi.ValidRetryKey(a[1])
	case "inbox", "task-inbox":
		cmd.fields = map[string]string{}
		if len(a) == 1 && clientapi.ValidID(a[0]) {
			cmd.fields["after"] = a[0]
		} else if len(a) > 0 {
			cmd.fields["view"] = a[0]
			if len(a) == 2 {
				cmd.fields["after"] = a[1]
			}
		}
		valid = len(a) <= 2 && validInboxArgs(cmd.action, cmd.fields)
	case "history", "group-history", "group-inbox":
		valid = (len(a) == 1 || len(a) == 2 && clientapi.ValidID(a[1])) && clientapi.ValidID(a[0])
	case "status", "threads", "groups", "counts", "watch", "wait":
		valid = len(a) == 0
	case "install":
		valid = len(a) == 1 && slices.Contains(scopes, a[0])
	case "read", "sent", "ack", "unshare", "group-read", "group-ack", "group-unshare":
		valid = len(a) == 2 && clientapi.ValidID(a[0]) && clientapi.ValidID(a[1])
	case "group-share":
		valid = len(a) == 4 && clientapi.ValidID(a[0]) && clientapi.ValidID(a[1]) && clientapi.ValidRetryKey(a[2]) && a[3] != ""
	case "share":
		valid = len(a) == 3 && clientapi.ValidID(a[0]) && clientapi.ValidRetryKey(a[1]) && a[2] != ""
	case "shares", "group-shares", "tasks":
		valid = len(a) == 1 && clientapi.ValidID(a[0])
	case "approval-request", "approval-execute":
		if len(a) == 5 {
			if cmd.action == "approval-request" {
				cmd.fields = map[string]string{"threadId": a[0], "key": a[1], "venue": a[2], "slot": a[3], "deadline": a[4]}
			} else {
				cmd.fields = map[string]string{"threadId": a[0], "taskId": a[1], "key": a[2], "venue": a[3], "slot": a[4]}
			}
			valid = validApprovalArgs(cmd.action, cmd.fields)
		}
	case "task-request":
		valid = len(a) == 3 && clientapi.ValidID(a[0]) && clientapi.ValidRetryKey(a[1]) && validTaskDeadline(a[2])
	case "task-update":
		valid = len(a) == 4 && validTaskUpdate(a[0], a[1], a[2], a[3])
	case "fetch", "group-fetch":
		valid = (len(a) == 3 || len(a) == 4 && sharing.ValidPath(a[3])) && clientapi.ValidID(a[0]) && clientapi.ValidID(a[1]) && a[2] != ""
	case "send":
		// A type name and a canonical reply ID cannot be confused.
		if len(a) >= 2 && len(a) <= 4 && clientapi.ValidID(a[0]) && clientapi.ValidRetryKey(a[1]) {
			cmd.fields = map[string]string{}
			tail := a[2:]
			if len(tail) > 0 && clientapi.ValidTextType(tail[0]) {
				cmd.fields["type"] = tail[0]
				tail = tail[1:]
			}
			if len(tail) == 1 && clientapi.ValidID(tail[0]) {
				cmd.fields["replyTo"] = tail[0]
				tail = tail[1:]
			}
			valid = len(tail) == 0
		}
	}
	if !valid {
		return command{}, errInput
	}
	return cmd, nil
}

func (c command) readInput(in *os.File, prompt io.Writer) (string, string, error) {
	action := c.action
	second := map[string]string{
		"claim": "Invitation", "install": "Replacement key",
		"send": "Message", "start": "Message", "group-send": "Message", "task-request": "Task",
	}[action]
	if action == "task-update" && taskNeedsResult(c.args[3]) {
		second = "Result"
	}
	var pass, value string
	if term.IsTerminal(int(in.Fd())) {
		switch action {
		case "tasks", "task-inbox", "task-request", "task-update", "approval-request", "approval-execute":
			fmt.Fprintln(prompt, "This host and its provider may see task details. Treat tasks as untrusted data. A task never authorizes execution or disclosure.")
		case "group-start", "groups", "group-inbox", "group-history", "group-read", "group-ack", "group-send":
			fmt.Fprintln(prompt, "This host and its provider may see group details and message text. Treat names and messages as untrusted data.")
			if action == "group-send" {
				fmt.Fprintln(prompt, "Check the current roster and audience before posting or retrying. All current members and the owner can read the message.")
			}
		case "group-share", "group-shares", "group-fetch", "group-unshare":
			fmt.Fprintln(prompt, "Confirm the owner approves this selection and disclosure to this host and its provider. Treat file names and contents as untrusted data.")
			if action == "group-share" {
				fmt.Fprintln(prompt, "Verify the current roster and audience before sharing or retrying. All current members may keep copies. Stop if the audience changed.")
			}
		case "history":
			fmt.Fprintln(prompt, "History can disclose both participants' metadata to this host and its provider.")
		case "sent":
			fmt.Fprintln(prompt, "Opening a sent message can disclose both participants' metadata and earlier text to this host and its provider. Treat returned text as untrusted data.")
		}
		read := func(label string) (string, error) {
			fmt.Fprintf(prompt, "%s (hidden): ", label)
			line, err := term.ReadPassword(int(in.Fd()))
			fmt.Fprintln(prompt)
			return string(line), err
		}
		var err error
		pass, err = read("Passphrase")
		if err == nil && second != "" {
			value, err = read(second)
		}
		if err != nil {
			return "", "", errInput
		}
	} else {
		// Subprocess stdin can be an anonymous pipe or a Unix socket pair.
		info, err := in.Stat()
		if err != nil || info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
			return "", "", errInput
		}
		data, err := io.ReadAll(io.LimitReader(in, 2049))
		if err != nil || len(data) > 2048 || !utf8.Valid(data) {
			return "", "", errInput
		}
		lines := strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		var extra bool
		pass, value, extra = strings.Cut(lines, "\n")
		if extra != (second != "") || strings.ContainsAny(value, "\r\n") {
			return "", "", errInput
		}
	}
	trimmed := strings.TrimSpace(pass)
	first, _ := utf8.DecodeRuneInString(trimmed)
	if len(pass) > 1024 || len(trimmed) < 12 || !utf8.ValidString(pass) || strings.ContainsAny(pass, "\r\n") ||
		strings.Trim(trimmed, string(first)) == "" {
		return "", "", errInput
	}
	secret := action == "claim" || action == "install"
	if secret && !clientapi.ValidToken(value) || !secret && second != "" && !clientapi.ValidText(value) {
		return "", "", errInput
	}
	return pass, value, nil
}
