package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func clientRequest(route, token, body string) *http.Request {
	r := httptest.NewRequest("POST", "/api/client/"+route, strings.NewReader(body))
	r.Host = authHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Agent-Client", "1")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestClientHTTPBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	const body = `{"scope":"send"}`
	key := h.service.muses["alex"].sendKey
	request := func() *http.Request { return clientRequest("identity", key, body) }
	demo := h
	demo.accounts = nil
	checkResponse(t, demo, request(), 403)
	r := request()
	r.Header.Set("Origin", origin)
	checkResponse(t, demo, r, 404)

	r = request()
	r.Method = "GET"
	checkResponse(t, h, r, 405)
	for _, route := range []string{"identity?x=y", "%69dentity", "identity/", "../client/identity", "unknown"} {
		checkResponse(t, h, clientRequest(route, key, body), 404)
	}
	r = request()
	r.Host = "127.0.0.1:9123"
	checkResponse(t, h, r, 403)
	invite, err := h.service.registry.Invite(t.Context(), h.service.tokens["alex"], "nova")
	if err != nil {
		t.Fatal(err)
	}
	c := clientFixture()
	claim := func() *http.Request { return c.claim("@alex/nova", invite) }
	for _, header := range []string{"Origin", "Cookie", "Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Other", "X-Owner-Session", "Referer", "X-Agent-Client", "Authorization"} {
		r = claim()
		r.Header.Add(header, "")
		checkResponse(t, h, r, 403)
	}
	for _, v := range []string{"", "0", "1, 1"} {
		r = claim()
		r.Header.Del("X-Agent-Client")
		if v != "" {
			r.Header.Set("X-Agent-Client", v)
		}
		checkResponse(t, h, r, 403)
	}
	for _, v := range []string{"", "Basic " + key, "Bearer  " + key, "Bearer " + key + "=", "Bearer " + key[:42] + "B", "Bearer " + key + ", Bearer " + key} {
		r = request()
		r.Header.Del("Authorization")
		if v != "" {
			r.Header.Set("Authorization", v)
		}
		checkResponse(t, h, r, 401)
	}
	r = request()
	r.Header.Add("Authorization", "Bearer "+key)
	checkResponse(t, h, r, 401)
	r = claim()
	r.Header.Set("Origin", origin)
	checkResponse(t, h, r, 403)
	r = claim()
	r.Header.Set("Authorization", "Bearer "+key)
	checkResponse(t, h, r, 403)
	checkResponse(t, h, claim(), 200)
	checkResponse(t, h, request(), 403) // A valid, active Muse grant is not a client grant.
	for _, bad := range []string{"", "null", "{}", "[]", body + "{}", body + strings.Repeat(" ", 4096), `{"Scope":"send"}`, `{"scope":"other"}`, `{"scope":"send","id":"x"}`, `{"scope":"send","scope":"send"}`, `{"scope":null}`} {
		checkResponse(t, h, clientRequest("identity", key, bad), 400)
	}
	for route, bad := range map[string][]string{
		"claim": {"{}", `{"invitation":"x"}`},
		"inbox": {"null", `{"threadId":"x"}`},
		"send":  {`{"key":"a","body":"b"}`, `{"threadId":"t","key":"a","body":"b","replyTo":null}`, `{"threadId":"t","key":"a","body":"b","replyTo":""}`, `{"threadId":"t","key":"a","body":"` + strings.Repeat("x", 513) + `"}`},
		"read":  {`{"id":"m"}`, `{"threadID":"t","id":"m"}`},
	} {
		token := key
		if route == "claim" {
			token = ""
		}
		for _, b := range bad {
			checkResponse(t, h, clientRequest(route, token, b), 400)
		}
	}
}

type testClient struct{ read, send, listen string }

func clientFixture() testClient {
	read, _ := newSecret()
	send, _ := newSecret()
	listen, _ := newSecret()
	return testClient{read, send, listen}
}

func (c testClient) claim(address, invitation string) *http.Request {
	digest := func(s string) string {
		d := sha256.Sum256([]byte(s))
		return encodeID(d[:])
	}
	return clientRequest("claim", "", fmt.Sprintf(`{"address":%q,"invitation":%q,"readDigest":%q,"sendDigest":%q,"listenDigest":%q}`, address, invitation, digest(c.read), digest(c.send), digest(c.listen)))
}

func responseFields(t *testing.T, w *httptest.ResponseRecorder, count int) map[string]string {
	t.Helper()
	var fields map[string]string
	if w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != count {
		t.Fatal("wrong response shape")
	}
	return fields
}

func TestClientHTTPClaimAndScopes(t *testing.T) {
	h, _ := accountHandler(t)
	s := h.service
	ctx := t.Context()
	invitation, err := s.registry.Invite(ctx, s.tokens["alex"], "nova")
	if err != nil {
		t.Fatal(err)
	}
	c := clientFixture()
	checkResponse(t, h, c.claim("@sam/nova", invitation), 403)
	identity := responseFields(t, checkResponse(t, h, c.claim("@alex/nova", invitation), 200), 2)
	checkResponse(t, h, c.claim("@alex/nova", invitation), 403)
	agent := findAgent(t, readOwner(t, s, "alex"), "nova")
	if agent.Status != "pending" || agent.ID != identity["id"] || identity["address"] != "@alex/nova" {
		t.Fatal("bad claim")
	}
	checkResponse(t, h, clientRequest("identity", c.read, `{"scope":"read"}`), 403)
	if err := s.registry.Approve(ctx, s.tokens["alex"], agent.ID); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{"read": c.read, "send": c.send, "listen": c.listen}
	for scope, key := range keys {
		for asked := range keys {
			status := 403
			if asked == scope {
				status = 200
			}
			w := checkResponse(t, h, clientRequest("identity", key, fmt.Sprintf(`{"scope":%q}`, asked)), status)
			if status == 200 {
				fields := responseFields(t, w, 2)
				if fields["id"] != agent.ID || fields["address"] != agent.Address {
					t.Fatal("wrong client identity")
				}
			}
		}
		if scope != "read" {
			checkResponse(t, h, clientRequest("inbox", key, "{}"), 403)
		}
	}
	w := checkResponse(t, h, clientRequest("inbox", c.read, "{}"), 200)
	if w.Body.String() != `{"items":[]}` {
		t.Fatal("expected empty inbox")
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	checkResponse(t, h, clientRequest("inbox", c.read, "{}").WithContext(ctx), 500)
}

type accountView struct{ Snapshot }

func viewAccount(t *testing.T, h handler, b browser, path, body string) accountView {
	t.Helper()
	w := checkResponse(t, h, b.request(path, body), 200)
	var v accountView
	if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Clients == nil || !strings.Contains(w.Body.String(), `"clients":[`) {
		t.Fatal("missing persistent client projection")
	}
	if v.Handoff == nil {
		if strings.Contains(w.Body.String(), `"handoff"`) {
			t.Fatal("unexpected handoff")
		}
	} else if v.Handoff.Secret == "" || strings.Count(w.Body.String(), v.Handoff.Secret) != 1 {
		t.Fatal("secret missing or exposed more than once")
	}
	return v
}

func ownerSession(t *testing.T, h handler, owner, code string) browser {
	t.Helper()
	flow, o := startFlow(t, h, strings.Replace(setupBody(code), "alex", owner, 1))
	w := checkResponse(t, h, flow.request(finishPath, newKey(t).credential(t, o, origin, "", 0)), 200)
	var data struct{ SessionID string }
	if json.Unmarshal(w.Body.Bytes(), &data) != nil || data.SessionID == "" {
		t.Fatal("missing owner session")
	}
	checkSession(t, w, owner, data.SessionID)
	return browser{cookie: secureCookie(t, w), id: data.SessionID}
}

func (v accountView) action(fields string, args ...any) string {
	return fmt.Sprintf(`{"version":%d,%s}`, v.Version, fmt.Sprintf(fields, args...))
}

func TestPersistentClientHandoff(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "alex", codes["alex"])
	before := viewAccount(t, h, a, alexPath, "")
	invite := before.action(`"kind":"invite","name":"nova"`)
	for _, bad := range []browser{{id: a.id}, {cookie: a.cookie}, {cookie: a.cookie, id: "stale"}} {
		checkResponse(t, h, bad.request(actions, invite), 401)
	}
	checkResponse(t, h, a.request(samPath+"/actions", invite), 403)
	for _, name := range []string{"Host", "Origin", "Authorization", "X-Agent-Client"} {
		r := a.request(actions, invite)
		switch name {
		case "Host":
			r.Host = "localhost:1234"
		case "Origin":
			r.Header.Del("Origin")
		default:
			r.Header.Add(name, "1")
		}
		checkResponse(t, h, r, 403)
	}
	checkResponse(t, h, a.request(actions, before.action(`"kind":"invite","name":"nova","peer":"@sam/nova"`)), 400)
	issued := viewAccount(t, h, a, actions, invite)
	if issued.Handoff == nil || issued.Handoff.Address != "@alex/nova" || issued.Handoff.Scope != "" || issued.Handoff.Kind != "invite" || len(issued.Agents) != len(before.Agents) || issued.Version != before.Version+1 {
		t.Fatal("expected just an invitation")
	}
	checkResponse(t, h, a.request(actions, invite), 409)
	check := func(secret string) {
		t.Helper()
		data := checkResponse(t, h, a.request(alexPath, ""), 200).Body.String()
		if strings.Contains(data, secret) || strings.Contains(data, `"handoff"`) {
			t.Fatal("secret in refresh")
		}
	}
	check(issued.Handoff.Secret)
	c := clientFixture()
	checkResponse(t, h, c.claim("@alex/nova", issued.Handoff.Secret), 200)
	pending := viewAccount(t, h, a, alexPath, "")
	id := findAgent(t, pending.Snapshot, "nova").ID
	const approve = `"kind":"approve","agentId":%q`
	checkResponse(t, h, a.request(actions, issued.action(approve, id)), 409)
	approved := viewAccount(t, h, a, actions, pending.action(approve, id))
	const rotate = `"kind":"rotate","agentId":%q,"scope":"send"`
	muse := viewAccount(t, h, a, actions, approved.action(rotate, h.service.muses["alex"].id))
	if approved.Handoff != nil || muse.Handoff != nil {
		t.Fatal("unrelated action exposed credentials")
	}
	rotated := viewAccount(t, h, a, actions, muse.action(rotate, id))
	if rotated.Handoff == nil || rotated.Handoff.Address != "@alex/nova" || rotated.Handoff.Kind != "rotate" || rotated.Handoff.Scope != "send" {
		t.Fatal("missing client rotation")
	}
	key := rotated.Handoff.Secret
	check(key)
	checkResponse(t, h, a.request(actions, muse.action(rotate, id)), 409)
	auth := func(key string, want int) {
		t.Helper()
		checkResponse(t, h, clientRequest("identity", key, `{"scope":"send"}`), want)
	}
	auth(c.send, 403)
	auth(key, 200)
	revoked := viewAccount(t, h, a, actions, rotated.action(`"kind":"revoke","agentId":%q,"scope":"send"`, id))
	auth(key, 403)
	disabled := viewAccount(t, h, a, actions, revoked.action(`"kind":"disable","agentId":%q`, id))
	if revoked.Handoff != nil || disabled.Handoff != nil {
		t.Fatal("credential replayed")
	}
	checkResponse(t, h, a.request(actions, disabled.action(rotate, id)), 403)
	checkResponse(t, h, clientRequest("inbox", c.read, "{}"), 403)
}

func TestPersistentClientConsent(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "alex", codes["alex"])
	b := ownerSession(t, h, "sam", codes["sam"])
	alex := func() accountView { t.Helper(); return viewAccount(t, h, a, alexPath, "") }
	sam := func() accountView { t.Helper(); return viewAccount(t, h, b, samPath, "") }
	post := func(v accountView, status int, fields string, args ...any) accountView {
		t.Helper()
		browser := a
		if v.Owner == "sam" {
			browser = b
		}
		body := v.action(fields, args...)
		path := "/api/owners/" + v.Owner + "/actions"
		if status != 200 {
			checkResponse(t, h, browser.request(path, body), status)
			return accountView{}
		}
		return viewAccount(t, h, browser, path, body)
	}
	c := clientFixture()
	issued := post(alex(), 200, `"kind":"invite","name":"nova"`)
	if issued.Handoff == nil {
		t.Fatal("missing invite")
	}
	checkResponse(t, h, c.claim("@alex/nova", issued.Handoff.Secret), 200)
	pending := alex()
	id := findAgent(t, pending.Snapshot, "nova").ID
	const ask = `"kind":"request","agentId":%q,"body":"note","key":%q`
	const target = ask + `,"peer":%q`
	const accept = `"kind":"accept","threadId":%q`
	const send = `"kind":"send","threadId":%q,"body":"second","key":"58577fe4-5b3f-4d78-842b-03ba90211cfc"`
	muse := h.service.muses["sam"]
	post(sam(), 403, target, muse.id, noteKey, "@alex/nova")
	post(pending, 200, `"kind":"approve","agentId":%q`, id)
	post(alex(), 403, target, id, noteKey, "@alex/nova")
	post(alex(), 403, target, h.service.muses["alex"].id, noteKey, "@alex/nova")
	for _, peer := range []string{"@alex/codex", "@alex/muse", "@alex/nov", "@alex/Nova", "nova", "@sam/nova"} {
		post(sam(), 403, target, muse.id, noteKey, peer)
	}
	seeded := post(sam(), 200, ask, muse.id, replyKey)
	active := post(alex(), 200, accept, seeded.Thread.ID)
	firstMuse := active.Thread.Messages[0].ID
	outgoing := post(sam(), 200, target, muse.id, noteKey, "@alex/nova")
	incoming := alex()
	if len(outgoing.Clients) != 1 || len(incoming.Clients) != 1 {
		t.Fatal("missing conversation")
	}
	out, in := outgoing.Clients[0], incoming.Clients[0]
	thread := out.Thread.ID
	if thread == "" || thread == seeded.Thread.ID || in.Thread.ID != thread || in.Thread.State != "incoming" || out.Thread.State != "outgoing" || out.Local != "@sam/muse" || in.Local != "@alex/nova" || out.Peer != in.Local || in.Peer != out.Local || in.Thread.Note != "note" || len(in.Thread.Messages) != 0 {
		t.Fatal("wrong owner projection")
	}
	inbox := func(want int) []map[string]string {
		t.Helper()
		w := checkResponse(t, h, clientRequest("inbox", c.read, "{}"), 200)
		var data struct{ Items []map[string]string }
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Items) != want || data.Items == nil {
			t.Fatal("incorrect inbox")
		}
		return data.Items
	}
	inbox(0)
	read := func(id string) *http.Request {
		return clientRequest("read", c.read, fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, id))
	}
	checkResponse(t, h, read(firstMuse), 403)
	submit := func(key, threadID, reply string) *http.Request {
		return clientRequest("send", key, fmt.Sprintf(`{"threadId":%q,"key":"retry","body":"answer","replyTo":%q}`, threadID, reply))
	}
	checkResponse(t, h, submit(c.send, thread, firstMuse), 403)
	post(outgoing, 403, accept, thread)
	post(incoming, 403, accept, "other")
	accepted := post(incoming, 200, accept, thread)
	post(incoming, 409, accept, thread)
	post(accepted, 403, send, thread)
	post(accepted, 400, send+`,"agentId":%q`, thread, id)
	if len(accepted.Clients) != 1 || len(accepted.Clients[0].Thread.Messages) != 1 {
		t.Fatal("first note not released")
	}
	note := accepted.Clients[0].Thread.Messages[0]
	item := inbox(1)[0]
	if len(item) != 5 || item["threadId"] != thread || item["id"] != note.ID || item["from"] != "@sam/muse" || item["at"] != note.At.UTC().Format(time.RFC3339Nano) || item["replyTo"] != "" {
		t.Fatal("incorrect metadata")
	}
	fields := responseFields(t, checkResponse(t, h, read(note.ID), 200), 6)
	if fields["body"] != "note" || fields["id"] != note.ID || fields["threadId"] != thread {
		t.Fatal("wrong note")
	}
	checkResponse(t, h, submit(c.read, thread, note.ID), 403)
	checkResponse(t, h, submit(c.send, thread, firstMuse), 403)
	checkResponse(t, h, submit(c.send, seeded.Thread.ID, firstMuse), 403)
	checkResponse(t, h, submit(muse.sendKey, thread, note.ID), 403)
	reply := func() string {
		return responseFields(t, checkResponse(t, h, submit(c.send, thread, note.ID), 200), 1)["id"]
	}
	linked := reply()
	if linked == "" || reply() != linked {
		t.Fatal("retry created new identity")
	}
	checkResponse(t, h, read(linked), 403)
	inbox(1)
	post(accepted, 409, `"kind":"disconnect","threadId":%q`, thread)
	updated := sam()
	messages := updated.Clients[0].Thread.Messages
	if updated.Version != outgoing.Version+2 || updated.Thread.ID != seeded.Thread.ID || len(updated.Thread.Messages) != 1 || len(messages) != 2 || messages[1].ReplyTo != note.ID || messages[1].From != "@alex/nova" || messages[1].Body != "answer" || messages[1].ID != linked {
		t.Fatal("unexpected linked reply or retry event")
	}
	post(updated, 200, send, thread)
	if inbox(2)[0]["id"] != note.ID {
		t.Fatal("incorrect ordering")
	}
	closed := post(alex(), 200, `"kind":"disconnect","threadId":%q`, thread)
	if len(closed.Clients) != 0 || len(sam().Clients) != 0 {
		t.Fatal("closed link still projected")
	}
	inbox(0)
	checkResponse(t, h, read(note.ID), 403)
	checkResponse(t, h, submit(c.send, thread, note.ID), 403)
	post(sam(), 403, target, muse.id, noteKey, "@alex/nova")
}

func TestClientClaimRace(t *testing.T) {
	h, codes := accountHandler(t)
	owner := ownerSession(t, h, "alex", codes["alex"])
	current := viewAccount(t, h, owner, alexPath, "")
	const invite = `"kind":"invite","name":"nova"`
	first := viewAccount(t, h, owner, actions, current.action(invite))
	second := viewAccount(t, h, owner, actions, first.action(invite))
	if first.Handoff == nil || second.Handoff == nil {
		t.Fatal("missing invitation")
	}
	checkResponse(t, h, clientFixture().claim("@alex/nova", first.Handoff.Secret), 403)

	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		r := clientFixture().claim("@alex/nova", second.Handoff.Secret)
		go func() {
			<-start
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			results <- w
		}()
	}
	close(start)
	won, lost := <-results, <-results
	if lost.Code == 200 {
		won, lost = lost, won
	}
	if won.Code != 200 || lost.Code != 403 || lost.Body.Len() != 0 {
		t.Fatal("expected exactly one successful claim")
	}
	after := viewAccount(t, h, owner, alexPath, "")
	id := responseFields(t, won, 2)["id"]
	if after.Version != second.Version+1 || findAgent(t, after.Snapshot, "nova").ID != id {
		t.Fatal("wrong winning identity")
	}
	checkResponse(t, h, owner.request(actions, second.action(invite)), 409)
}
