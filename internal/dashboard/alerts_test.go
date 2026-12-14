package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"agent-messenger/internal/clientapi"
)

func TestInboxAlertBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	c := approvedClient(t, h, "jerome", "reader")
	for _, tc := range []struct{ route, key, other string }{
		{"counts", c.read, c.listen}, {"wait", c.listen, c.read},
	} {
		checkResponse(t, h, clientRequest(tc.route, "", "{}"), 401)
		for _, key := range []string{c.send, tc.other, h.service.tokens["jerome"]} {
			checkResponse(t, h, clientRequest(tc.route, key, "{}"), 403)
		}
		r := clientRequest(tc.route, tc.key, "{}")
		r.Header.Set("Origin", "http://"+authHost)
		checkResponse(t, h, r, 403)
		for _, bad := range []string{"null", "[]", `{"extra":0}`, `{"cursor":null}`, `{"cursor":""}`, `{"cursor":"abc"}`, `{"timeout":0}`,
			fmt.Sprintf(`{"cursor":%q,"cursor":%q}`, c.listen, c.listen)} {
			checkResponse(t, h, clientRequest(tc.route, tc.key, bad), 400)
		}
	}
	checkResponse(t, h, clientRequest("counts", c.read, fmt.Sprintf(`{"cursor":%q}`, c.listen)), 400)
	post := contractExchange(t, h)
	counts := post(clientRequest("counts", c.read, "{}"))
	if counts["direct"] != float64(0) || counts["group"] != float64(0) {
		t.Fatal("initial counts")
	}
	signal := post(clientRequest("wait", c.listen, "{}"))
	if signal["pending"] != false || !clientapi.ValidToken(signal["cursor"].(string)) {
		t.Fatal("initial signal")
	}
	again := post(clientRequest("wait", c.listen, fmt.Sprintf(`{"cursor":%q}`, c.listen)))
	if again["cursor"] != signal["cursor"] {
		t.Fatal("unstable initial signal")
	}
}

// All operations run on a virtual clock. A wait must return on a relevant
// commit, without waiting for the timer or holding up another request.
func TestInboxAlertWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := accountHandler(t)
		writer := approvedProjectClient(t, h, "jerome", "writer", "kite")
		reader := approvedProjectClient(t, h, "jerome", "reader", "kite")
		other := approvedProjectClient(t, h, "jerome", "other", "kite")
		id := findAgent(t, readOwner(t, h.service, "jerome"), "reader").ID
		thread := startContact(t, h, "jerome", writer, "@jerome/reader", "open")
		unrelated := startContact(t, h, "jerome", writer, "@jerome/other", "other")
		post := contractExchange(t, h)
		signal := post(clientRequest("wait", reader.listen, "{}"))
		if signal["pending"] != true {
			t.Fatal("missing first note")
		}
		wait := func(ctx context.Context) chan *httptest.ResponseRecorder {
			t.Helper()
			r := clientRequest("wait", reader.listen, fmt.Sprintf(`{"cursor":%q}`, signal["cursor"])).WithContext(ctx)
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() { w := httptest.NewRecorder(); h.ServeHTTP(w, r); result <- w }()
			synctest.Wait()
			if len(result) != 0 {
				t.Fatal("unchanged cursor returned immediately")
			}
			return result
		}
		finish := func(result chan *httptest.ResponseRecorder, status int) {
			t.Helper()
			synctest.Wait()
			select {
			case w := <-result:
				if w.Code != status || status != 200 && w.Body.Len() != 0 {
					t.Fatal("unexpected wait response", w.Code)
				}
				if status == 200 {
					var next contractObject
					if json.Unmarshal(w.Body.Bytes(), &next) != nil || len(next) != 2 {
						t.Fatal("unexpected signal fields")
					}
					signal = next
				}
			default:
				t.Fatal("wait missed a change")
			}
		}
		send := func(thread, key string) {
			post(clientRequest("send", writer.send, fmt.Sprintf(`{"threadId":%q,"key":%q,"body":"private"}`, thread, key)))
		}
		before := signal["cursor"]
		a, b := wait(t.Context()), wait(t.Context())
		send(unrelated, "unrelated")
		post(clientRequest("counts", other.read, "{}"))
		synctest.Wait()
		if len(a)+len(b) != 0 {
			t.Fatal("unrelated delivery woke reader")
		}
		send(thread, "two")
		finish(a, 200)
		updated := signal["cursor"]
		finish(b, 200)
		if updated == before || updated != signal["cursor"] || signal["pending"] != true {
			t.Fatal("lost change on nonempty queue")
		}
		for _, item := range post(clientRequest("inbox", reader.read, "{}"))["items"].([]any) {
			next := wait(t.Context())
			post(clientRequest("ack", reader.read, fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, item.(contractObject)["id"])))
			finish(next, 200)
		}
		if signal["pending"] != false {
			t.Fatal("last acknowledgement did not clear signal")
		}
		source := post(clientRequest("send", reader.send, fmt.Sprintf(`{"threadId":%q,"key":"question","body":"hello"}`, thread)))["id"].(string)
		onReply := wait(t.Context())
		reply := post(clientRequest("runner-reply", writer.send, writer.runnerReply(thread, source, "answer")))
		finish(onReply, 200)
		if signal["pending"] != true {
			t.Fatal("automatic reply did not wake listener")
		}
		onAck := wait(t.Context())
		post(clientRequest("ack", reader.read, fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, reply["id"])))
		finish(onAck, 200)
		group := post(clientRequest("group-start", writer.send, `{"name":"review","key":"group","peers":["@jerome/reader"]}`))["id"].(string)
		applyOwner(t, h.service, "jerome", Action{Kind: "approveGroup", GroupID: group}, nil)
		audience := post(clientRequest("groups", writer.read, "{}"))["items"].([]any)[0].(contractObject)["audience"]
		onPost := wait(t.Context())
		post(clientRequest("group-send", writer.send, fmt.Sprintf(`{"groupId":%q,"audience":%q,"key":"one","body":"private"}`, group, audience)))
		finish(onPost, 200)
		if signal["pending"] != true {
			t.Fatal("group delivery did not wake listener")
		}
		onClose := wait(t.Context())
		applyOwner(t, h.service, "jerome", Action{Kind: "closeGroup", GroupID: group}, nil)
		finish(onClose, 200)
		if signal["pending"] != false {
			t.Fatal("closed group still visible")
		}
		// Both a task request and a requester cancellation must wake a live
		// listener. A retry must stay silent even while mail is pending.
		applyOwner(t, h.service, "jerome", Action{Kind: "enableDelegation", ThreadID: thread}, nil)
		deadline := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
		ask := fmt.Sprintf(`{"threadId":%q,"key":"task","body":"private","deadline":%q}`, thread, deadline)
		onRequest := wait(t.Context())
		task := post(clientRequest("task-request", writer.send, ask))["id"]
		finish(onRequest, 200)
		requestCursor := signal["cursor"]
		onCancel := wait(t.Context())
		post(clientRequest("task-request", writer.send, ask))
		synctest.Wait()
		if len(onCancel) != 0 {
			t.Fatal("retry produced a duplicate alert")
		}
		post(clientRequest("task-update", writer.send, fmt.Sprintf(`{"threadId":%q,"taskId":%q,"key":"stop","action":"cancel"}`, thread, task)))
		finish(onCancel, 200)
		if signal["pending"] != true || signal["cursor"] == requestCursor {
			t.Fatal("task update failed to signal new mail")
		}
		ctx, cancel := context.WithCancel(t.Context())
		pending := wait(ctx)
		cancel()
		finish(pending, 500)
		blocked := wait(t.Context())
		applyOwner(t, h.service, "jerome", Action{Kind: "rotate", AgentID: id, Scope: "listen"}, nil)
		finish(blocked, 403)
		post(clientRequest("counts", reader.read, "{}"))
	})
}

func TestInboxAlertRecheckAtTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := accountHandler(t)
		reader := approvedClient(t, h, "jerome", "reader")
		s := h.service
		id := findAgent(t, readOwner(t, s, "jerome"), "reader").ID
		post := contractExchange(t, h)
		signal := post(clientRequest("wait", reader.listen, "{}"))
		req := func() string { return fmt.Sprintf(`{"cursor":%q}`, signal["cursor"]) }
		now := time.Now()
		same := post(clientRequest("wait", reader.listen, req()))
		if time.Since(now) != 3*time.Second || same["cursor"] != signal["cursor"] || same["pending"] != false {
			t.Fatal("idle wait was not bounded")
		}
		// Bypass service notification to exercise the final authorization check.
		w := httptest.NewRecorder()
		r := clientRequest("wait", reader.listen, req())
		done := make(chan struct{})
		go func() { defer close(done); h.ServeHTTP(w, r) }()
		synctest.Wait()
		if err := s.registry.Revoke(t.Context(), s.tokens["jerome"], id, "listen"); err != nil {
			t.Fatal(err)
		}
		<-done
		if w.Code != 403 || w.Body.Len() != 0 {
			t.Fatal("timeout reused revoked authority")
		}
	})
}

func TestInboxAlertServerShutdown(t *testing.T) {
	s, _ := openPersistent(t, filepath.Join(t.TempDir(), "profile"))
	h := s.http.Handler.(handler)
	reader := approvedClient(t, h, "jerome", "reader")
	signal, err := s.registry.InboxSignal(t.Context(), reader.listen)
	if err != nil {
		t.Fatal(err)
	}
	r := request(t, s, "POST", "/api/client/wait", fmt.Sprintf(`{"cursor":%q}`, signal.Cursor))
	r.Header = clientRequest("wait", reader.listen, "{}").Header
	finished := make(chan bool, 1)
	go func() {
		client := http.Client{Timeout: 5 * time.Second}
		resp, err := client.Do(r)
		if resp != nil {
			resp.Body.Close()
		}
		finished <- err != nil || resp.StatusCode != 200
	}()
	// Wait for registration under the service lock, then close during the wait.
	deadline := time.After(2 * time.Second)
	for {
		h.service.mu.Lock()
		ready := h.service.inboxChanged != nil
		h.service.mu.Unlock()
		if ready {
			break
		}
		select {
		case <-deadline:
			t.Fatal("no active listener")
		case <-finished:
			t.Fatal("wait ended before shutdown")
		case <-time.After(time.Millisecond):
		}
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		if err != nil || !<-finished {
			t.Fatal("shutdown did not interrupt wait")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown waited for the full polling interval")
	}
}
