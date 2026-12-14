package dashboard

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-messenger/internal/identity"
)

func remoteRequest(route, token, body string) *http.Request {
	r := clientRequest(route, token, body)
	r.URL.Path = strings.Replace(r.URL.Path, "/client/", "/remote/", 1)
	r.RequestURI = strings.Replace(r.RequestURI, "/client/", "/remote/", 1)
	return r
}

func proxyCall(t *testing.T, proxy http.Handler, r *http.Request, want int) string {
	t.Helper()
	r.Host = "room.example"
	r.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s returned %d, want %d", r.URL.Path, w.Code, want)
	}
	if auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); auth != "" && strings.Contains(w.Body.String(), auth) {
		t.Fatal("reflected a bearer")
	}
	return w.Body.String()
}

func TestRemoteOwnerAndHTTPBoundary(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "alex", codes["alex"])
	b := ownerSession(t, h, "sam", codes["sam"])
	start := viewAccount(t, h, a, alexPath, "")
	create := start.action(`"kind":"createRemote","name":"pico"`)
	checkResponse(t, h, a.request(actions, create), 400)
	h.service.guestOrigin = "https://room.example"
	checkResponse(t, h, browser{}.request(actions, create), 401)
	checkResponse(t, h, a.request(actions, start.action(`"kind":"createRemote","name":"pico","scope":"read"`)), 400)
	current := viewAccount(t, h, a, actions, create)
	if current.Handoff == nil || current.Handoff.Kind != "createRemote" || current.Handoff.Address != "@alex/pico" || len(current.Agents) != 1 || !current.Agents[0].Remote || current.Agents[0].AutoReply {
		t.Fatal("missing remote handoff or wrong default")
	}
	key, id := current.Handoff.Secret, current.Agents[0].ID
	if strings.Contains(checkResponse(t, h, a.request(alexPath, ""), 200).Body.String(), key) {
		t.Fatal("replayed key")
	}
	checkResponse(t, h, a.request(actions, create), 409)
	rotate := `"kind":"rotateRemote","agentId":%q`
	sam := readOwner(t, h.service, "sam")
	checkResponse(t, h, b.request("/api/owners/sam/actions", accountView{sam}.action(rotate, id)), 403)
	checkResponse(t, h, clientRequest("inbox", key, "{}"), 403)
	checkResponse(t, h, remoteRequest("status", key, "{}"), 403)
	proxy := newGuestIngress("room.example", h.service)
	do := func(r *http.Request, want int) { t.Helper(); proxyCall(t, proxy, r, want) }
	do(clientRequest("inbox", key, "{}"), 404)
	do(guestRequest("status", key, "{}"), 403)
	do(remoteRequest("status", h.service.tokens["alex"], "{}"), 403)
	do(remoteRequest("status", "", "{}"), 401)
	do(remoteRequest("status?", key, "{}"), 404)
	for _, route := range []string{"join", "threads", "start", "leave", "invite", "rotate", "history", "read", "files", "groups", "tasks", "../guest/inbox"} {
		do(remoteRequest(route, key, "{}"), 404)
	}
	for _, header := range []string{"Cookie", "Origin", "Referer", "X-Owner-Session", "Sec-Fetch-Site"} {
		req := remoteRequest("status", key, "{}")
		req.Header.Add(header, "x")
		do(req, 403)
	}
	for route, body := range map[string]string{"send": `{"key":"ok","body":"hi"}`, "inbox": "null", "status": `{"peer":"@sam/muse"}`, "listen": `{"consent":true}`, "check": "{}", "ack": "{}", "reply": "{}", "listener": `{"consent":true}`} {
		do(remoteRequest(route, key, body), 400)
	}
}

func TestRemoteTextOnlyVisibility(t *testing.T) {
	h, codes := accountHandler(t)
	h.service.guestOrigin = "https://room.example"
	a := ownerSession(t, h, "alex", codes["alex"])
	b := ownerSession(t, h, "sam", codes["sam"])
	alex := viewAccount(t, h, a, alexPath, "")
	viewAccount(t, h, a, actions, alex.action(`"kind":"createRemote","name":"pico"`))
	terminal := approvedClient(t, h, "sam", "cli")
	thread := startContact(t, h, "sam", terminal, "@alex/pico", "hello")
	check := func() {
		t.Helper()
		for _, w := range []*httptest.ResponseRecorder{
			checkResponse(t, h, a.request(alexPath, ""), 200),
			checkResponse(t, h, b.request(samPath, ""), 200),
		} {
			var payload struct {
				Clients []struct {
					TextOnly bool `json:"textOnly"`
				} `json:"clients"`
			}
			if json.Unmarshal(w.Body.Bytes(), &payload) != nil || len(payload.Clients) != 1 || !payload.Clients[0].TextOnly {
				t.Fatal("missing text-only constraint on direct room")
			}
		}
	}
	check()
	if err := h.service.registry.DecidePair(t.Context(), h.service.tokens["alex"], thread, "accept"); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestRemoteGuestRoundTrip(t *testing.T) {
	h, codes := accountHandler(t)
	h.service.guestOrigin = "https://room.example"
	a := ownerSession(t, h, "alex", codes["alex"])
	act := func(format string, args ...any) accountView {
		t.Helper()
		cur := viewAccount(t, h, a, alexPath, "")
		return viewAccount(t, h, a, actions, cur.action(format, args...))
	}
	created := act(`"kind":"createRemote","name":"pico"`)
	key, id := created.Handoff.Secret, created.Agents[0].ID
	proxy := newGuestIngress("room.example", h.service)
	call := func(route, body string, want int) string {
		t.Helper()
		return proxyCall(t, proxy, remoteRequest(route, key, body), want)
	}
	pass := act(`"kind":"guestPass","agentId":%q`, id)
	var g identity.GuestPass
	claim := proxyCall(t, proxy, guestRequest("join", pass.Handoff.Secret, `{"host":"@alex/pico","consent":true}`), 200)
	if json.Unmarshal([]byte(claim), &g) != nil || g.Code == "" {
		t.Fatal("claim")
	}
	proxyCall(t, proxy, remoteRequest("status", g.Secret, "{}"), 403)
	if strings.Contains(call("status", "{}", 200), g.Address) {
		t.Fatal("pending guest disclosed")
	}
	act(`"kind":"approveGuest","passId":%q`, g.ID)
	var status struct {
		Threads []struct {
			ThreadID string `json:"threadId"`
			Peer     string `json:"peer"`
		} `json:"threads"`
	}
	if json.Unmarshal([]byte(call("status", "{}", 200)), &status) != nil || len(status.Threads) != 1 || status.Threads[0].Peer != g.Address {
		t.Fatal("missing room")
	}
	thread := status.Threads[0].ThreadID
	var lease identity.GuestLease
	if json.Unmarshal([]byte(call("listen", `{"consent":true,"autoReconnect":true}`, 200)), &lease) != nil || !lease.AutoReconnect || lease.PublicKey == "" {
		t.Fatal("lease")
	}
	if !strings.Contains(call("listener", "{}", 200), lease.PublicKey) {
		t.Fatal("lost listener")
	}
	proxyCall(t, proxy, guestRequest("send", g.Secret, `{"key":"first","body":"Hello Pico"}`), 200)
	check := fmt.Sprintf(`{"publicKey":%q}`, lease.PublicKey)
	var inbox struct {
		Items []struct {
			ID     string `json:"id"`
			Body   string `json:"body"`
			Thread string `json:"threadId"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(call("check", check, 200)), &inbox) != nil || len(inbox.Items) == 0 {
		t.Fatal("no messages")
	}
	m := inbox.Items[len(inbox.Items)-1]
	if m.Body != "Hello Pico" || m.Thread != thread {
		t.Fatal("wrong incoming message")
	}
	reply := fmt.Sprintf(`{"publicKey":%q,"threadId":%q,"id":%q,"body":"Hi there"}`, lease.PublicKey, thread, m.ID)
	call("inbox", `{"after":"not-an-id"}`, 400)
	call("check", fmt.Sprintf(`{"publicKey":%q,"after":%q}`, lease.PublicKey, m.ID), 200)
	call("inbox", check, 400)
	call("reply", reply, 403)
	act(`"kind":"enableRemoteReplies","agentId":%q`, id)
	call("reply", reply, 200)
	call("reply", reply, 403)
	if strings.Contains(call("inbox", fmt.Sprintf(`{"after":%q}`, m.ID), 200), "Hello Pico") {
		t.Fatal("cursor was not exclusive")
	}
	if strings.Contains(call("inbox", "{}", 200), "Hello Pico") {
		t.Fatal("reply failed to acknowledge source")
	}
	call("send", fmt.Sprintf(`{"threadId":%q,"key":"more","body":"One more"}`, thread), 200)
	guestInbox := proxyCall(t, proxy, guestRequest("inbox", g.Secret, "{}"), 200)
	if !strings.Contains(guestInbox, "Hi there") || !strings.Contains(guestInbox, "One more") {
		t.Fatal("missing delivery")
	}
	rotated := act(`"kind":"rotateRemote","agentId":%q`, id)
	call("status", "{}", 403)
	if rotated.Handoff == nil || rotated.Handoff.Kind != "rotateRemote" || rotated.Handoff.Secret == key {
		t.Fatal("rotation")
	}
	key = rotated.Handoff.Secret
	call("check", check, 403)
	if strings.Contains(call("status", "{}", 200), `"autoReply":true`) {
		t.Fatal("inherited automatic replies")
	}
	proxyCall(t, proxy, guestRequest("leave", g.Secret, "{}"), 200)
	if strings.Contains(call("status", "{}", 200), g.Address) {
		t.Fatal("room remained open")
	}
	act(`"kind":"disable","agentId":%q`, id)
	call("status", "{}", 403)
}
