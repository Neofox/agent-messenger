package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-messenger/internal/api"
	"agent-messenger/internal/mailbox"
)

type recoveryClient struct {
	http         *http.Client
	url          string
	mailboxToken string
	waitToken    string
}

func (c recoveryClient) request(t *testing.T, method, path, data string, status int, result any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.url+path, strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	token := c.mailboxToken
	if path == "/v1/wait" {
		token = c.waitToken
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if data != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("%s %s returned %d, want %d", method, path, resp.StatusCode, status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		if err := json.Unmarshal(body, result); err != nil {
			t.Fatalf("%s %s returned invalid JSON: %v", method, path, err)
		}
	} else if len(body) != 0 {
		t.Fatalf("%s %s returned %d bytes, want an empty body", method, path, len(body))
	}
}

type inboxItem struct {
	ID   int64
	From string
}

func (c recoveryClient) checkInbox(t *testing.T, want ...inboxItem) {
	t.Helper()
	var inbox struct{ Items []inboxItem }
	c.request(t, "GET", "/v1/inbox", "", 200, &inbox)
	if inbox.Items == nil || !slices.Equal(inbox.Items, want) {
		t.Fatalf("inbox returned %+v, want %+v", inbox.Items, want)
	}
}

func (c recoveryClient) checkMessage(t *testing.T, item inboxItem, body string) {
	t.Helper()
	var got struct {
		ID         int64
		From, Body string
	}
	c.request(t, "GET", fmt.Sprintf("/v1/messages/%d", item.ID), "", 200, &got)
	if got.ID != item.ID || got.From != item.From || got.Body != body {
		t.Fatalf("message %d has unexpected ID, sender or body", item.ID)
	}
}

func TestRecovery(t *testing.T) {
	tokens := map[string]api.Principal{
		"test-mailbox-a":       {Agent: "a"},
		"test-notifications-a": {Agent: "a", WaitOnly: true},
		"test-mailbox-b":       {Agent: "b"},
		"test-notifications-b": {Agent: "b", WaitOnly: true},
	}
	path := filepath.Join(t.TempDir(), "mail.sqlite")
	var closeServer func()
	t.Cleanup(func() {
		if closeServer != nil {
			closeServer()
		}
	})
	restart := func() (recoveryClient, recoveryClient) {
		t.Helper()
		if closeServer != nil {
			closeServer()
			closeServer = nil
		}
		store, err := mailbox.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(api.New(store, tokens, api.Timing{}))
		newClient := func(agent string) recoveryClient {
			return recoveryClient{
				http:         &http.Client{Transport: &http.Transport{}, Timeout: 10 * time.Second},
				url:          server.URL,
				mailboxToken: "test-mailbox-" + agent,
				waitToken:    "test-notifications-" + agent,
			}
		}
		a, b := newClient("a"), newClient("b")
		closeServer = func() {
			a.http.CloseIdleConnections()
			b.http.CloseIdleConnections()
			server.Close()
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}
		return a, b
	}

	a, b := restart()
	const send = `{"to":"b","key":"trial-01","body":"Blue kite"}`
	var sent struct{ ID int64 }
	a.request(t, "POST", "/v1/messages", send, 201, &sent)
	if sent.ID <= 0 {
		t.Fatal("send returned a nonpositive ID")
	}
	original := inboxItem{ID: sent.ID, From: "a"}
	var notification struct{ Pending bool }
	b.request(t, "GET", "/v1/wait", "", 200, &notification)
	if !notification.Pending {
		t.Fatal("wait did not signal pending mail")
	}
	b.checkInbox(t, original)
	b.checkMessage(t, original, "Blue kite")

	a, b = restart()
	b.checkInbox(t, original)
	b.checkMessage(t, original, "Blue kite")
	var retry struct{ ID int64 }
	a.request(t, "POST", "/v1/messages", send, 200, &retry)
	if retry.ID != original.ID {
		t.Fatalf("retry returned ID %d, want %d", retry.ID, original.ID)
	}
	b.checkInbox(t, original)
	ack := fmt.Sprintf("/v1/messages/%d/ack", original.ID)
	b.request(t, "POST", ack, "", 204, nil)
	b.request(t, "POST", ack, "", 204, nil)

	a, b = restart()
	b.checkInbox(t)
	var reply struct{ ID int64 }
	b.request(t, "POST", "/v1/messages", `{"to":"a","key":"trial-02","body":"reply"}`, 201, &reply)
	if reply.ID <= 0 || reply.ID == original.ID {
		t.Fatalf("reply returned unexpected ID %d", reply.ID)
	}
	replyPath := fmt.Sprintf("/v1/messages/%d", reply.ID)
	b.request(t, "GET", replyPath, "", 404, nil)
	b.request(t, "POST", replyPath+"/ack", "", 404, nil)
	replyItem := inboxItem{ID: reply.ID, From: "b"}
	a.checkInbox(t, replyItem)
	a.checkMessage(t, replyItem, "reply")
	a.request(t, "POST", replyPath+"/ack", "", 204, nil)
	a.checkInbox(t)
}
