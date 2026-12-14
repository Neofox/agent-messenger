package dashboard

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	key := h.service.tokens["jerome"]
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
	invite, err := h.service.registry.Invite(t.Context(), h.service.tokens["jerome"], "nova")
	if err != nil {
		t.Fatal(err)
	}
	c := clientFixture()
	claim := func() *http.Request { return c.claim("@jerome/nova", invite) }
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
	checkResponse(t, h, request(), 403) // Owner authority cannot be used as a client grant.
	for _, bad := range []string{"", "null", "{}", "[]", body + "{}", body + strings.Repeat(" ", 4096), `{"Scope":"send"}`, `{"scope":"other"}`, `{"scope":"send","id":"x"}`, `{"scope":"send","scope":"send"}`, `{"scope":null}`} {
		checkResponse(t, h, clientRequest("identity", key, bad), 400)
	}
	for route, bad := range map[string][]string{
		"claim": {"{}", `{"invitation":"x"}`},
		"start": {
			"{}", `{"key":"k","body":"x"}`, `{"peer":null,"key":"k","body":"x"}`,
			`{"peer":"@sean/nova","key":"a b","body":"x"}`, `{"peer":"@sean/nova","key":"k","body":" "}`,
			`{"peer":"@sean/nova","key":"k","body":"` + strings.Repeat("x", 513) + `"}`,
			`{"peer":"@sean/nova","key":"k","body":"x","replyTo":"m"}`, `{"peer":"@sean/nova","peer":"@jerome/nova","key":"k","body":"x"}`,
		},
		"threads": {"null", `{"peer":"@sean/nova"}`},
		"inbox": {
			"null", `{"threadId":"x"}`, `{"after":""}`, `{"after":null}`, `{"after":"x"}`, `{"after":1}`,
			`{"after":"AAAAAAAAAAAAAAAAAAAAAB"}`, `{"After":"AAAAAAAAAAAAAAAAAAAAAA"}`,
			`{"after":"AAAAAAAAAAAAAAAAAAAAAA","after":"AAAAAAAAAAAAAAAAAAAAAA"}`,
			`{"after":"AAAAAAAAAAAAAAAAAAAAAA","limit":25}`,
			`{"view":""}`, `{"view":null}`, `{"view":"Internal"}`, `{"view":"trusted "}`, `{"view":{}}`,
			`{"view":"pending"}`, `{"view":"all","view":"notes"}`, `{"view":"notes","after":null}`,
		},
		"send": {`{"key":"a","body":"b"}`, `{"threadId":"t","key":"a","body":"b","replyTo":null}`, `{"threadId":"t","key":"a","body":"b","replyTo":""}`, `{"threadId":"t","key":"a","body":"` + strings.Repeat("x", 513) + `"}`},
		"read": {`{"id":"m"}`, `{"threadID":"t","id":"m"}`},
		"ack":  {`{"id":"m"}`, `{"threadId":"t"}`, `{"threadID":"t","id":"m"}`, `{"threadId":"t","id":null}`, `{"threadId":"t","id":""}`, `{"threadId":"t","id":"m","id":"m"}`, `{"threadId":"t","id":"m","body":"x"}`},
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

func clientDigest(key string) string {
	d := sha256.Sum256([]byte(key))
	return encodeID(d[:])
}

func (c testClient) claim(address, invitation string) *http.Request {
	return clientRequest("claim", "", fmt.Sprintf(`{"address":%q,"invitation":%q,"readDigest":%q,"sendDigest":%q,"listenDigest":%q}`, address, invitation, clientDigest(c.read), clientDigest(c.send), clientDigest(c.listen)))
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
	invitation, err := s.registry.Invite(ctx, s.tokens["jerome"], "nova")
	if err != nil {
		t.Fatal(err)
	}
	c := clientFixture()
	checkResponse(t, h, c.claim("@sean/nova", invitation), 403)
	identity := responseFields(t, checkResponse(t, h, c.claim("@jerome/nova", invitation), 200), 2)
	checkResponse(t, h, c.claim("@jerome/nova", invitation), 403)
	agent := findAgent(t, readOwner(t, s, "jerome"), "nova")
	if agent.Status != "pending" || agent.ID != identity["id"] || identity["address"] != "@jerome/nova" {
		t.Fatal("bad claim")
	}
	checkResponse(t, h, clientRequest("identity", c.read, `{"scope":"read"}`), 403)
	if err := s.registry.ApproveClient(ctx, s.tokens["jerome"], agent.ID, "household"); err != nil {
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
	if w.Body.String() != `{"items":[],"remaining":0}` {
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
	var top map[string]json.RawMessage
	if json.Unmarshal(w.Body.Bytes(), &top) != nil || top["thread"] != nil {
		t.Fatal("persistent owner payload must not include the demo thread")
	}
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
	flow, o := startFlow(t, h, strings.Replace(setupBody(code), "jerome", owner, 1))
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
	a := ownerSession(t, h, "jerome", codes["jerome"])
	before := viewAccount(t, h, a, jeromePath, "")
	invite := before.action(`"kind":"invite","name":"nova"`)
	for _, bad := range []browser{{id: a.id}, {cookie: a.cookie}, {cookie: a.cookie, id: "stale"}} {
		checkResponse(t, h, bad.request(actions, invite), 401)
	}
	checkResponse(t, h, a.request(seanPath+"/actions", invite), 403)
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
	checkResponse(t, h, a.request(actions, before.action(`"kind":"invite","name":"nova","peer":"@sean/nova"`)), 400)
	issued := viewAccount(t, h, a, actions, invite)
	if issued.Handoff == nil || issued.Handoff.Address != "@jerome/nova" || issued.Handoff.Scope != "" || issued.Handoff.Kind != "invite" || len(issued.Agents) != len(before.Agents) || issued.Version != before.Version+1 {
		t.Fatal("expected just an invitation")
	}
	checkResponse(t, h, a.request(actions, invite), 409)
	check := func(secret string) {
		t.Helper()
		data := checkResponse(t, h, a.request(jeromePath, ""), 200).Body.String()
		if strings.Contains(data, secret) || strings.Contains(data, `"handoff"`) {
			t.Fatal("secret in refresh")
		}
	}
	check(issued.Handoff.Secret)
	c := clientFixture()
	checkResponse(t, h, c.claim("@jerome/nova", issued.Handoff.Secret), 200)
	pending := viewAccount(t, h, a, jeromePath, "")
	id := findAgent(t, pending.Snapshot, "nova").ID
	checkResponse(t, h, a.request(actions, pending.action(`"kind":"approve","agentId":%q`, id)), 400)
	checkResponse(t, h, a.request(actions, pending.action(`"kind":"disable","agentId":%q,"project":"kite"`, id)), 400)
	const approve = `"kind":"approve","agentId":%q,"project":"kite"`
	checkResponse(t, h, a.request(actions, issued.action(approve, id)), 409)
	approved := viewAccount(t, h, a, actions, pending.action(approve, id))
	agent := findAgent(t, approved.Snapshot, "nova")
	if agent.Project != "kite" || agent.ProjectPaused || approved.Version != pending.Version+1 || approved.Events[len(approved.Events)-1].Scope != "kite" {
		t.Fatal("approval lost project or audit")
	}
	const rotate = `"kind":"rotate","agentId":%q,"scope":"send"`
	if approved.Handoff != nil {
		t.Fatal("unrelated action exposed credentials")
	}
	rotated := viewAccount(t, h, a, actions, approved.action(rotate, id))
	if rotated.Handoff == nil || rotated.Handoff.Address != "@jerome/nova" || rotated.Handoff.Kind != "rotate" || rotated.Handoff.Scope != "send" {
		t.Fatal("missing client rotation")
	}
	key := rotated.Handoff.Secret
	check(key)
	checkResponse(t, h, a.request(actions, approved.action(rotate, id)), 409)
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

func approvedClient(t *testing.T, h handler, owner, name string) testClient {
	t.Helper()
	return approvedProjectClient(t, h, owner, name, "household")
}

func approvedProjectClient(t *testing.T, h handler, owner, name, project string) testClient {
	t.Helper()
	s := h.service
	invite, err := s.registry.Invite(t.Context(), s.tokens[owner], name)
	if err != nil {
		t.Fatal("invite failed")
	}
	c := clientFixture()
	r := c.claim("@"+owner+"/"+name, invite)
	r.Host = h.host
	id := responseFields(t, checkResponse(t, h, r, 200), 2)["id"]
	if s.registry.ApproveClient(t.Context(), s.tokens[owner], id, project) != nil {
		t.Fatal("approval failed")
	}
	return c
}

// startContact submits an agent's first note and records the sender owner's approval.
// For a cross-owner request the recipient owner still needs to accept it.
func startContact(t *testing.T, h handler, owner string, sender testClient, peer, key string) string {
	t.Helper()
	s := h.service
	link, err := s.registry.ClientStart(t.Context(), sender.send, peer, key, "note")
	if err != nil || s.registry.DecidePair(t.Context(), s.tokens[owner], link.ThreadID, "allow") != nil {
		t.Fatal("sender could not propose and release a note")
	}
	return link.ThreadID
}

func TestClientLinks(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	jerome := func() accountView { return viewAccount(t, h, a, jeromePath, "") }
	sean := func() accountView { return viewAccount(t, h, b, seanPath, "") }
	sender := approvedClient(t, h, "sean", "nova")
	receiver := approvedClient(t, h, "jerome", "nova")
	before, remote := sean(), jerome()
	const start = `{"peer":"@jerome/nova","key":"one","body":"fixture"}`
	for _, key := range []string{sender.listen, sender.read, h.service.tokens["sean"]} {
		checkResponse(t, h, clientRequest("start", key, start), 403)
	}
	for _, key := range []string{sender.listen, sender.send} {
		checkResponse(t, h, clientRequest("threads", key, "{}"), 403)
	}
	for _, peer := range []string{"@sean/nova", "@jerome/codex", "@jerome/muse", "@jerome/nov", "@jerome/Nova", "nova", "@sean/unknown"} {
		checkResponse(t, h, clientRequest("start", sender.send, strings.Replace(start, "@jerome/nova", peer, 1)), 403)
	}
	for _, r := range []*http.Request{clientRequest("start", sender.send, start), clientRequest("threads", sender.read, "{}")} {
		r.Header.Set("Origin", origin)
		checkResponse(t, h, r, 403)
	}
	link := responseFields(t, checkResponse(t, h, clientRequest("start", sender.send, start), 200), 3)
	thread := link["threadId"]
	if thread == "" || link["peer"] != "@jerome/nova" || link["state"] != "pending" {
		t.Fatal("incorrect start metadata")
	}
	checkThreads := func(key, peer, state string) {
		t.Helper()
		w := checkResponse(t, h, clientRequest("threads", key, "{}"), 200)
		var result struct{ Items []map[string]string }
		want := []map[string]string{}
		if peer != "" {
			want = append(want, map[string]string{"threadId": thread, "peer": peer, "state": state})
		}
		if json.Unmarshal(w.Body.Bytes(), &result) != nil || !reflect.DeepEqual(result.Items, want) {
			t.Fatal("incorrect thread visibility")
		}
	}
	checkThreads(sender.read, "@jerome/nova", "pending")
	checkThreads(receiver.read, "", "")
	proposed := sean()
	if len(proposed.Clients) != 1 || proposed.Clients[0].Thread.State != "proposed" || proposed.Clients[0].Thread.Note != "fixture" || !reflect.DeepEqual(remote, jerome()) {
		t.Fatal("incorrect private proposal")
	}
	const allow = `"kind":"allow","threadId":%q`
	const accept = `"kind":"accept","threadId":%q`
	path := seanPath + "/actions"
	checkResponse(t, h, b.request(path, before.action(allow, thread)), 409)
	checkResponse(t, h, b.request(path, proposed.action(allow+`,"body":"x"`, thread)), 400)
	checkResponse(t, h, a.request(actions, remote.action(accept, thread)), 403)
	checkResponse(t, h, a.request(actions, remote.action(allow, thread)), 403)
	checkResponse(t, h, a.request(path, proposed.action(allow, thread)), 403)
	released := viewAccount(t, h, b, path, proposed.action(allow, thread))
	incoming := jerome()
	if len(released.Clients) != 1 || released.Clients[0].Thread.State != "outgoing" || len(incoming.Clients) != 1 || incoming.Clients[0].Thread.State != "incoming" || incoming.Clients[0].Thread.Note != "fixture" {
		t.Fatal("incorrect released request")
	}
	checkThreads(receiver.read, "", "")
	active := viewAccount(t, h, a, actions, incoming.action(accept, thread))
	checkThreads(receiver.read, "@sean/nova", "active")
	checkThreads(sender.read, "@jerome/nova", "active")
	if len(active.Clients) != 1 || len(active.Clients[0].Thread.Messages) != 1 || active.Clients[0].Thread.Messages[0].From != "@sean/nova" {
		t.Fatal("incorrect released sender")
	}
	checkResponse(t, h, a.request(actions, active.action(`"kind":"send","threadId":%q,"key":%q,"body":"x"`, thread, replyKey)), 400)
	if !reflect.DeepEqual(active, jerome()) {
		t.Fatal("owner authored a message")
	}
}

func TestPersistentClientConsent(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	jerome := func() accountView { t.Helper(); return viewAccount(t, h, a, jeromePath, "") }
	sean := func() accountView { t.Helper(); return viewAccount(t, h, b, seanPath, "") }
	post := func(v accountView, status int, fields string, args ...any) accountView {
		t.Helper()
		browser := a
		if v.Owner == "sean" {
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
	issued := post(jerome(), 200, `"kind":"invite","name":"nova"`)
	if issued.Handoff == nil {
		t.Fatal("missing invite")
	}
	checkResponse(t, h, c.claim("@jerome/nova", issued.Handoff.Secret), 200)
	pending := jerome()
	id := findAgent(t, pending.Snapshot, "nova").ID
	const ask = `"kind":"request","agentId":%q,"body":"note","key":%q`
	const target = ask + `,"peer":%q`
	const accept = `"kind":"accept","threadId":%q`
	const send = `"kind":"send","threadId":%q,"body":"second","key":"58577fe4-5b3f-4d78-842b-03ba90211cfc"`
	sender := approvedClient(t, h, "sean", "muse")
	senderID := findAgent(t, sean().Snapshot, "muse").ID
	post(sean(), 400, target, senderID, noteKey, "@jerome/nova")
	post(pending, 200, `"kind":"approve","agentId":%q,"project":"household"`, id)
	post(jerome(), 400, target, id, noteKey, "@jerome/nova")
	before := sean()
	post(before, 400, ask, senderID, replyKey)
	if !reflect.DeepEqual(before, sean()) {
		t.Fatal("owner created a request")
	}
	// Keep a distinct, accepted pair to verify exact thread and message isolation.
	outsider := approvedClient(t, h, "sean", "reviewer")
	unrelated := startContact(t, h, "sean", sender, "@sean/reviewer", replyKey)
	other := sean().Clients[0].Thread.Messages[0].ID
	post(sean(), 400, send, unrelated)
	startContact(t, h, "sean", sender, "@jerome/nova", noteKey)
	outgoing := sean()
	incoming := jerome()
	if len(outgoing.Clients) != 2 || len(incoming.Clients) != 1 {
		t.Fatal("missing conversation")
	}
	out, in := outgoing.Clients[0], incoming.Clients[0]
	thread := out.Thread.ID
	if thread == "" || thread == unrelated || in.Thread.ID != thread || in.Thread.State != "incoming" || out.Thread.State != "outgoing" || out.Local != "@sean/muse" || in.Local != "@jerome/nova" || out.Peer != in.Local || in.Peer != out.Local || in.Thread.Note != "note" || len(in.Thread.Messages) != 0 {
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
	checkResponse(t, h, read(other), 403)
	submit := func(key, threadID, reply string) *http.Request {
		return clientRequest("send", key, fmt.Sprintf(`{"threadId":%q,"key":"retry","body":"answer","replyTo":%q}`, threadID, reply))
	}
	checkResponse(t, h, submit(c.send, thread, other), 403)
	post(outgoing, 403, accept, thread)
	post(incoming, 403, accept, "other")
	accepted := post(incoming, 200, accept, thread)
	post(incoming, 409, accept, thread)
	post(accepted, 400, send, thread)
	post(accepted, 400, send+`,"agentId":%q`, thread, id)
	if len(accepted.Clients) != 1 || len(accepted.Clients[0].Thread.Messages) != 1 {
		t.Fatal("first note not released")
	}
	note := accepted.Clients[0].Thread.Messages[0]
	item := inbox(1)[0]
	if len(item) != 8 || item["type"] != "message" || item["origin"] != "trusted" || item["kind"] != "request" || item["threadId"] != thread || item["id"] != note.ID || item["from"] != "@sean/muse" || item["at"] != note.At.UTC().Format(time.RFC3339Nano) || item["replyTo"] != "" {
		t.Fatal("incorrect metadata")
	}
	fields := responseFields(t, checkResponse(t, h, read(note.ID), 200), 9)
	if fields["body"] != "note" || fields["id"] != note.ID || fields["threadId"] != thread {
		t.Fatal("wrong note")
	}
	checkResponse(t, h, submit(c.read, thread, note.ID), 403)
	checkResponse(t, h, submit(c.send, thread, other), 403)
	checkResponse(t, h, submit(c.send, unrelated, other), 403)
	checkResponse(t, h, submit(outsider.send, thread, note.ID), 403)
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
	updated := sean()
	messages := updated.Clients[0].Thread.Messages
	if updated.Version != outgoing.Version+2 || len(updated.Clients) != 2 || updated.Clients[1].Thread.ID != unrelated || len(updated.Clients[1].Thread.Messages) != 1 || len(messages) != 2 || messages[1].ReplyTo != note.ID || messages[1].From != "@jerome/nova" || messages[1].Body != "answer" || messages[1].ID != linked {
		t.Fatal("unexpected linked reply or retry event")
	}
	post(updated, 400, send, thread)
	if _, err := h.service.registry.SendDirect(t.Context(), sender.send, thread, "second", "second", ""); err != nil {
		t.Fatal("second incoming message failed")
	}
	if inbox(2)[0]["id"] != note.ID {
		t.Fatal("incorrect ordering")
	}
	closed := post(jerome(), 200, `"kind":"disconnect","threadId":%q`, thread)
	if len(closed.Clients) != 0 || len(sean().Clients) != 1 || sean().Clients[0].Thread.ID != unrelated {
		t.Fatal("closed link still projected")
	}
	inbox(0)
	checkResponse(t, h, read(note.ID), 403)
	checkResponse(t, h, submit(c.send, thread, note.ID), 403)
	post(sean(), 400, target, senderID, noteKey, "@jerome/nova")
}

func TestClientClaimRace(t *testing.T) {
	h, codes := accountHandler(t)
	owner := ownerSession(t, h, "jerome", codes["jerome"])
	current := viewAccount(t, h, owner, jeromePath, "")
	const invite = `"kind":"invite","name":"nova"`
	first := viewAccount(t, h, owner, actions, current.action(invite))
	second := viewAccount(t, h, owner, actions, first.action(invite))
	if first.Handoff == nil || second.Handoff == nil {
		t.Fatal("missing invitation")
	}
	checkResponse(t, h, clientFixture().claim("@jerome/nova", first.Handoff.Secret), 403)

	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		r := clientFixture().claim("@jerome/nova", second.Handoff.Secret)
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
	after := viewAccount(t, h, owner, jeromePath, "")
	id := responseFields(t, won, 2)["id"]
	if after.Version != second.Version+1 || findAgent(t, after.Snapshot, "nova").ID != id {
		t.Fatal("wrong winning identity")
	}
	checkResponse(t, h, owner.request(actions, second.action(invite)), 409)
}

func TestClientAck(t *testing.T) {
	ctx := t.Context()
	h, codes, path := accountFixture(t)
	s := h.service
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	jerome := func() accountView { t.Helper(); return viewAccount(t, h, a, jeromePath, "") }
	sean := func() accountView { t.Helper(); return viewAccount(t, h, b, seanPath, "") }
	enroll := func(name string) (testClient, string) {
		t.Helper()
		c := clientFixture()
		v := viewAccount(t, h, a, actions, jerome().action(`"kind":"invite","name":%q`, name))
		id := responseFields(t, checkResponse(t, h, c.claim("@jerome/"+name, v.Handoff.Secret), 200), 2)["id"]
		viewAccount(t, h, a, actions, jerome().action(`"kind":"approve","agentId":%q,"project":"household"`, id))
		return c, id
	}
	c, id := enroll("nova")
	other, _ := enroll("other")
	peer := approvedClient(t, h, "sean", "muse")
	thread := startContact(t, h, "sean", peer, "@jerome/nova", noteKey)
	target := func(id string) string { return fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, id) }
	ack := func(key, id string, want int) {
		t.Helper()
		w := checkResponse(t, h, clientRequest("ack", key, target(id)), want)
		if want == 200 {
			got := responseFields(t, w, 2)
			if got["threadId"] != thread || got["id"] != id {
				t.Fatal("ack returned the wrong identifiers")
			}
		}
	}
	// Exercise a genuine pending target even though neither API reveals its ID.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal("open held fixture")
	}
	defer db.Close()
	var held string
	if err := db.QueryRowContext(ctx, "SELECT id FROM direct_messages WHERE thread_id = ?", thread).Scan(&held); err != nil {
		t.Fatal("missing held fixture")
	}
	const mark = `"kind":"markRead","threadId":%q,"messageId":%q`
	ack(c.read, held, 403)
	checkResponse(t, h, a.request(actions, jerome().action(mark, thread, held)), 403)
	checkThreadCounts(t, jerome().Clients[0].Thread, 0, 0)
	accepted := viewAccount(t, h, a, actions, jerome().action(`"kind":"accept","threadId":%q`, thread))
	first := accepted.Clients[0].Thread.Messages[0].ID
	if first != held {
		t.Fatal("released note changed identity")
	}
	second, err := s.registry.SendDirect(ctx, peer.send, thread, "second", "fixture", "")
	if err != nil {
		t.Fatal("incoming message failed")
	}
	out, err := s.registry.SendDirect(ctx, c.send, thread, "reply", "fixture", first)
	if err != nil {
		t.Fatal("client reply failed")
	}
	before, remote := jerome(), sean()
	checkThreadCounts(t, before.Clients[0].Thread, 2, 2)
	checkThreadCounts(t, remote.Clients[0].Thread, 1, 1)
	ack("", second, 401)
	for _, key := range []string{c.send, c.listen, other.read} {
		ack(key, second, 403)
	}
	ack(c.read, out, 403)
	r := clientRequest("ack", c.read, target(second))
	r.Header.Set("Origin", origin)
	checkResponse(t, h, r, 403)
	r = clientRequest("ack", c.read, target(second))
	r.Header.Del("X-Agent-Client")
	checkResponse(t, h, r, 403)
	if !reflect.DeepEqual(before, jerome()) {
		t.Fatal("refused requests changed unread state")
	}
	for range 2 {
		ack(c.read, second, 200)
	}
	checkResponse(t, h, clientRequest("read", c.read, target(second)), 200)
	now := jerome()
	checkThreadCounts(t, now.Clients[0].Thread, 2, 1)
	if now.Version != before.Version {
		t.Fatal("ack changed the owner version")
	}
	body := before.action(mark, thread, second)
	checkResponse(t, h, browser{}.request(actions, body), 401)
	checkResponse(t, h, b.request(actions, body), 403)
	checkResponse(t, h, a.request(actions, accepted.action(mark, thread, first)), 409)
	checkResponse(t, h, a.request(actions, before.action(mark+`,"peer":"@sean/muse"`, thread, second)), 400)
	marked := viewAccount(t, h, a, actions, body)
	checkThreadCounts(t, marked.Clients[0].Thread, 0, 1)
	if !reflect.DeepEqual(remote, sean()) {
		t.Fatal("local mark or ack visible to peer")
	}
	w := checkResponse(t, h, clientRequest("inbox", c.read, "{}"), 200)
	var inbox struct{ Items []map[string]string }
	if json.Unmarshal(w.Body.Bytes(), &inbox) != nil || len(inbox.Items) != 1 || inbox.Items[0]["id"] != first {
		t.Fatal("ack or owner mark lost earlier work")
	}
	rotate := func() string {
		t.Helper()
		return viewAccount(t, h, a, actions, jerome().action(`"kind":"rotate","agentId":%q,"scope":"read"`, id)).Handoff.Secret
	}
	key := rotate()
	ack(c.read, second, 403)
	ack(key, second, 200)
	viewAccount(t, h, a, actions, jerome().action(`"kind":"revoke","agentId":%q,"scope":"read"`, id))
	ack(key, second, 403)
	key = rotate()
	ack(key, second, 200)
	closed := viewAccount(t, h, a, actions, jerome().action(`"kind":"disconnect","threadId":%q`, thread))
	ack(key, second, 403)
	checkResponse(t, h, a.request(actions, closed.action(mark, thread, second)), 403)
}
