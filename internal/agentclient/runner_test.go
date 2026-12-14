//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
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
