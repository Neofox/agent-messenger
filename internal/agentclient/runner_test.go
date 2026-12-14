//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"agent-messenger/internal/clientapi"
)

func TestRunnerTransportFailure(t *testing.T) {
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := client{port: socket.Addr().(*net.TCPAddr).Port}
	socket.Close()
	err = c.post(t.Context(), "wait", "", struct{}{}, &struct{}{})
	if !IsTransient(err) || err.Error() != "unavailable" || IsTransient(errUnavailable) || IsTransient(errDenied) {
		t.Fatal("incorrect reconnect classification")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = c.post(ctx, "wait", "", struct{}{}, &struct{}{}); !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation")
	}
}

func TestRunnerItemValidation(t *testing.T) {
	const item = `{"threadId":"` + threadID + `","id":"` + messageID + `","body":"test"}`
	const valid = `{"items":[` + item + `]}`
	const other = "---AAAAAAAAAAAAAAAAAAA"
	for _, tc := range []struct {
		mode, id, after, reply string
		valid                  bool
	}{
		{"draft", "", "", valid, true},
		{"draft", messageID, "", valid, true},
		{"draft", "", "", `{"items":[]}`, true},
		{"reply", "", "", valid, true},
		{"reply", "", other, `{"items":[]}`, true},
		{"reply", messageID, "", valid, true},
		{"reply", messageID, "", `{"items":[]}`, false},
		{"reply", other, "", valid, false},
		{"reply", "", "", strings.Replace(valid, `"test"`, `" "`, 1), false},
		{"reply", "", "", strings.Replace(valid, `"test"`, `null`, 1), false},
		{"reply", "", "", `{"items":[` + item[:len(item)-1] + `,"deadline":null}]}`, false},
		{"task", messageID, "", `{"items":[` + item[:len(item)-1] + `,"deadline":"2099-01-01T00:00:00Z"}]}`, true},
		{"task", messageID, "", valid, false},
		{"draft", other, "", valid, false},
		{"draft", "", messageID, valid, false},
		{"draft", messageID, "", `{"items":[]}`, false},
		{"draft", "", "", `{"items":[` + item + `,` + item + `]}`, false},
		{"draft", "", "", `{"items":null}`, false},
		{"draft", "", "", `{"items":[` + item[:len(item)-1] + `,"deadline":null}]}`, false},
		{"draft", "", "", `{"items":[` + item[:len(item)-1] + `,"unexpected":"extra"}]}`, false},
		{"draft", "", "", `{"items":[{"id":"` + messageID + `","threadId":"` + other + `","body":"test"}]}`, false},
	} {
		req := clientapi.RunnerRequest{ThreadID: threadID, ID: tc.id, After: tc.after, Mode: tc.mode}
		if tc.mode == "reply" {
			req.MaxDepth = 2
		}
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			if r.Header.Get("Authorization") != "Bearer "+p.Keys["read"] {
				t.Error("wrong grant")
			}
			if r.URL.Path == "/api/client/identity" {
				json.MarshalWrite(w, p.identity)
				return
			}
			var got clientapi.RunnerRequest
			if r.URL.Path != "/api/client/runner-item" || json.UnmarshalRead(r.Body, &got) != nil || got != req {
				t.Error("unexpected runner request")
			}
			io.WriteString(w, tc.reply)
		})
		got, err := s.RunnerItem(t.Context(), req)
		if (err == nil) != tc.valid || err != nil && (IsTransient(err) || got != (clientapi.RunnerItem{})) {
			t.Errorf("unexpected response for %s %s", tc.mode, tc.reply)
		}
	}
}

func TestRunnerReply(t *testing.T) {
	for _, receipt := range []string{
		taskReceiptJSON, `null`, `{}`, `{"id":"bad"}`, `{"id":"` + messageID + `"}`,
		`{"id":"` + historyOutgoingID + `","extra":1}`, `{"id":"` + historyOutgoingID + `","id":"` + historyOutgoingID + `"}`,
	} {
		var verified, writes atomic.Uint32
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			auth := r.Header.Get("Authorization")
			if r.URL.Path == "/api/client/identity" {
				var in map[string]string
				if json.UnmarshalRead(r.Body, &in) != nil || len(in) != 1 || auth != "Bearer "+p.Keys[in["scope"]] {
					t.Error("wrong identity grant")
				}
				verified.Or(map[string]uint32{"read": 1, "send": 2, "listen": 4}[in["scope"]])
				json.MarshalWrite(w, p.identity)
				return
			}
			d := p.digests()
			want := clientapi.RunnerReply{ThreadID: threadID, ID: messageID, Body: "hello", ReadDigest: d.Read, ListenDigest: d.Listen, MaxDepth: 2}
			var got clientapi.RunnerReply
			if verified.Load() != 7 || r.URL.Path != "/api/client/runner-reply" || auth != "Bearer "+p.Keys["send"] ||
				json.UnmarshalRead(r.Body, &got, json.RejectUnknownMembers(true)) != nil || got != want {
				t.Error("unexpected publication or grant binding")
			}
			writes.Add(1)
			io.WriteString(w, receipt)
		})
		id, err := s.Reply(t.Context(), threadID, messageID, "hello", 2)
		if writes.Load() != 1 {
			t.Fatal("must send exactly once")
		}
		if receipt == taskReceiptJSON {
			if err != nil || id != historyOutgoingID {
				t.Fatal("missing reply receipt")
			}
		} else if !errors.Is(err, errUnavailable) || id != "" {
			t.Fatal("accepted malformed reply receipt")
		}
	}
}

func TestRunnerReplyAccess(t *testing.T) {
	if id, err := (&Session{}).Reply(t.Context(), threadID, messageID, "hello", 1); !IsDenied(err) || id != "" {
		t.Fatal("a session without grants must be denied")
	}
	for _, scope := range []string{"read", "listen", "send"} {
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			if r.URL.Path != "/api/client/identity" {
				t.Error("published without all grants")
			}
			if r.Header.Get("Authorization") == "Bearer "+p.Keys[scope] {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			json.MarshalWrite(w, p.identity)
		})
		check := func() {
			t.Helper()
			if id, err := s.Reply(t.Context(), threadID, messageID, "hello", 1); !IsDenied(err) || id != "" {
				t.Fatalf("ignored denied or missing %s access", scope)
			}
		}
		check()
		switch scope {
		case "read":
			s.readKey = ""
		case "listen":
			s.listenKey = ""
		case "send":
			s.sendKey = ""
		}
		check()
	}
}

func TestRunnerReplyRejectsInvalidInput(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	for _, tc := range []struct {
		thread, id, body string
		depth            int
	}{
		{"bad", messageID, "hello", 2}, {threadID, "", "hello", 2},
		{threadID, messageID, "hello", 0}, {threadID, messageID, "hello", 5},
		{threadID, messageID, " ", 1}, {threadID, messageID, strings.Repeat("🟢", 129), 1},
		{threadID, messageID, "\xff", 1},
	} {
		if id, err := s.Reply(t.Context(), tc.thread, tc.id, tc.body, tc.depth); !IsInvalidInput(err) || id != "" {
			t.Fatal("accepted invalid reply")
		}
	}
	if _, err := s.Call(t.Context(), "runner-reply", nil); !IsInvalidInput(err) {
		t.Fatal("MCP sessions must not dispatch runner-reply")
	}
}

func TestRunnerSendCapability(t *testing.T) {
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		if r.Header.Get("Authorization") != "Bearer "+p.Keys["send"] {
			t.Error("wrong grant")
		}
		if r.URL.Path == "/api/client/identity" {
			json.MarshalWrite(w, p.identity)
			return
		}
		var req map[string]string
		if r.URL.Path != "/api/client/task-update" || json.UnmarshalRead(r.Body, &req) != nil || len(req) != 5 || req["threadId"] != threadID || req["taskId"] != messageID || req["action"] != "complete" || req["result"] != "ok" || req["key"] != "done" {
			t.Error("unexpected write")
		}
		io.WriteString(w, `{"id":"`+threadID+`"}`)
	})
	if err := s.CheckSend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if id, err := s.Complete(t.Context(), threadID, messageID, "done", "ok"); err != nil || id != threadID {
		t.Fatal("completion failed")
	}
	if _, err := s.Complete(t.Context(), threadID, messageID, "done", ""); !IsInvalidInput(err) {
		t.Fatal("accepted empty result")
	}
	if _, err := s.Call(t.Context(), "runner-item", nil); !IsInvalidInput(err) {
		t.Fatal("MCP sessions must not dispatch runner-item")
	}
}
