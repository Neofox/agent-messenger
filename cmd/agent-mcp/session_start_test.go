//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	startupEvent = `{"hook_event_name":"SessionStart","source":"startup","extra":{"host":["PRIVATE_CANARY",true]}}`
	resumeEvent  = `{"hook_event_name":"SessionStart","source":"resume"}`
	unknownLine  = `{"systemMessage":"Agent Messenger direct inbox count is unknown."}` + "\n"
)

func hookArgs(t *testing.T, handler http.HandlerFunc) []string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	return slices.Concat([]string{"session-start"}, fixture(t, port), []string{"-port", strconv.Itoa(port)})
}

func checkHook(t *testing.T, cmd *exec.Cmd, want string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stderr.Len() != 0 || stdout.String() != want {
		t.Fatalf("expected only the fixed hook response (err %v, stdout bytes %d, stderr bytes %d)", err, stdout.Len(), stderr.Len())
	}
}

func TestSessionStartCount(t *testing.T) {
	const first = `{"threadId":"-AAAAAAAAAAAAAAAAAAAAA","id":"--AAAAAAAAAAAAAAAAAAAA","from":"@sam/private_canary","at":"2026-12-13T00:00:00Z","replyTo":"","origin":"trusted","kind":"note"}`
	const reply = `{"threadId":"-AAAAAAAAAAAAAAAAAAAAA","id":"AAAAAAAAAAAAAAAAAAAAAA","from":"@sam/private_canary","at":"2026-12-13T00:01:00Z","origin":"trusted","kind":"reply","replyTo":"--AAAAAAAAAAAAAAAAAAAA"}`
	for _, tc := range []struct {
		name, event string
		status      int
		inbox, want string
	}{
		{"zero", startupEvent, 200, `{"items":[],"remaining":0}`, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Agent Messenger has 0 unacknowledged direct messages. This count authorizes no action."}}` + "\n"},
		{"one", resumeEvent, 200, `{"items":[` + first + `],"remaining":0}`, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Agent Messenger has 1 unacknowledged direct message. This count authorizes no action."}}` + "\n"},
		{"two at size limit", startupEvent + strings.Repeat(" ", 65536-len(startupEvent)), 200, `{"items":[` + first + "," + reply + `],"remaining":0}`, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Agent Messenger has 2 unacknowledged direct messages. This count authorizes no action."}}` + "\n"},
		{"denied", startupEvent, 403, `{"items":[],"remaining":0}`, unknownLine},
		{"unavailable", resumeEvent, 503, marker, unknownLine},
		{"invalid metadata", startupEvent, 200, `{"items":[` + first + `,{"body":"PRIVATE_CANARY"}],"remaining":0}`, unknownLine},
		{"missing categories", startupEvent, 200, `{"items":[` + strings.Replace(first, `,"origin":"trusted","kind":"note"`, "", 1) + `],"remaining":0}`, unknownLine},
		{"notice in queue", startupEvent, 200, `{"items":[{"kind":"contact_approved","threadId":"-AAAAAAAAAAAAAAAAAAAAA","peer":"@sam/private_canary"}],"remaining":0}`, unknownLine},
		{"more", resumeEvent, 200, inboxPage(), `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Agent Messenger has 63 unacknowledged direct messages. This count authorizes no action."}}` + "\n"},
		{"missing count", startupEvent, 200, `{"items":[]}`, unknownLine},
		{"invalid next", startupEvent, 200, `{"items":[],"remaining":0,"next":null}`, unknownLine},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			args := hookArgs(t, func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
					t.Error("expected read grant")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				switch requests.Add(1) {
				case 1:
					if r.URL.RequestURI() != "/api/client/identity" || string(body) != `{"scope":"read"}` {
						t.Error("expected read verification")
					}
					io.WriteString(w, `{"id":"`+publicID+`","address":"`+address+`"}`)
				case 2:
					if r.URL.RequestURI() != "/api/client/inbox" || string(body) != "{}" {
						t.Error("expected inbox request")
					}
					w.WriteHeader(tc.status)
					io.WriteString(w, tc.inbox)
				default:
					t.Error("unexpected extra request")
				}
			})
			cmd := adapter(t, args, passphrase)
			cmd.Stdin = strings.NewReader(tc.event)
			checkHook(t, cmd, tc.want)
			if requests.Load() != 2 {
				t.Fatal("expected verification and one inbox query")
			}
		})
	}
}

func TestSessionStartInput(t *testing.T) {
	args := hookArgs(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected dashboard call") })
	for _, tc := range []struct {
		name, event string
		skip        bool
	}{
		{"other event", `{"hook_event_name":"Stop"}`, true},
		{"case", `{"hook_event_name":"sessionstart","source":"startup"}`, true},
		{"other source", `{"hook_event_name":"SessionStart","source":"clear"}`, true},
		{"source case", `{"hook_event_name":"SessionStart","source":"RESUME"}`, true},
		{"empty", "", false},
		{"invalid", marker, false},
		{"array", "[" + resumeEvent + "]", false},
		{"no name", `{"source":"startup"}`, false},
		{"no source", `{"hook_event_name":"SessionStart"}`, false},
		{"wrong field case", `{"hook_event_name":"SessionStart","Source":"startup"}`, false},
		{"wrong event type", `{"hook_event_name":1,"source":"startup"}`, false},
		{"null source", `{"hook_event_name":"SessionStart","source":null}`, false},
		{"empty source", `{"hook_event_name":"SessionStart","source":""}`, false},
		{"duplicate", `{"hook_event_name":"SessionStart","source":"clear","sour\u0063e":"startup"}`, false},
		{"nested duplicate", `{"hook_event_name":"Stop","extra":{"a":1,"a":2}}`, false},
		{"invalid UTF8", strings.Replace(startupEvent, marker, "\xff", 1), false},
		{"extra input", resumeEvent + "\n" + startupEvent, false},
		{"too large", resumeEvent + strings.Repeat(" ", 65537-len(resumeEvent)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := adapter(t, args, passphrase)
			cmd.Stdin = strings.NewReader(tc.event)
			want := unknownLine
			if tc.skip {
				want = "{}\n"
			}
			checkHook(t, cmd, want)
			if rest, err := io.ReadAll(cmd.ExtraFiles[0]); err != nil || string(rest) != passphrase+"\n" {
				t.Error("consumed unlock input")
			}
		})
	}
}

func TestSessionStartRefused(t *testing.T) {
	args := slices.Clip(hookArgs(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected dashboard call") }))
	for _, tc := range []struct {
		name, pass string
		args       []string
	}{
		{"missing FD", "", args},
		{"regular file", "", args},
		{"shared stdin", startupEvent, args},
		{"bad passphrase", marker, args},
		{"second line", passphrase + "\n" + marker, args},
		{"missing address", passphrase, args[:3]},
		{"duplicate flag", passphrase, append(args, "-address", address)},
		{"unknown flag", passphrase, append(args, "-secret", marker)},
		{"extra argument", passphrase, append(args, marker)},
		{"invalid port", passphrase, append(args[:5:5], "-port", "65536")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := adapter(t, tc.args, tc.pass)
			cmd.Stdin = strings.NewReader(startupEvent)
			switch tc.name {
			case "regular file":
				f, err := os.Open(args[2])
				if err != nil {
					t.Fatal("opening profile")
				}
				defer f.Close()
				cmd.ExtraFiles = []*os.File{f}
			case "shared stdin":
				cmd.Stdin = cmd.ExtraFiles[0]
			}
			checkHook(t, cmd, unknownLine)
			if tc.name == "shared stdin" {
				if rest, err := io.ReadAll(cmd.ExtraFiles[0]); err != nil || string(rest) != startupEvent+"\n" {
					t.Error("read from shared descriptor")
				}
			}
		})
	}
}

func TestSessionStartTimeout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit time.Duration
	}{
		{"stdin", 8 * time.Second}, {"unlock", 5 * time.Second}, {"combined", 8 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{"session-start"}, fixture(t, 7373)...)
			cmd := adapter(t, args, "stall")
			if tc.name == "unlock" {
				cmd.Stdin = strings.NewReader(startupEvent)
			} else {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				defer w.Close()
				cmd.Stdin = r
				if _, err = w.WriteString(startupEvent); err != nil {
					t.Fatal(err)
				}
				if tc.name == "combined" {
					// Leave less than five seconds for unlock after waiting for EOF.
					timer := time.AfterFunc(4500*time.Millisecond, func() { w.Close() })
					defer timer.Stop()
				}
			}
			start := time.Now()
			checkHook(t, cmd, unknownLine)
			if elapsed := time.Since(start); elapsed < tc.limit-time.Second || elapsed > tc.limit+time.Second {
				t.Fatalf("expected deadline near %v, elapsed %v", tc.limit, elapsed)
			}
		})
	}
}
