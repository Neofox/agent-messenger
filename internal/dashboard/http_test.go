package dashboard

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	jeromePath = "/api/owners/jerome"
	seanPath   = "/api/owners/sean"
	actions    = jeromePath + "/actions"
)

func request(t *testing.T, s *Server, method, path, body string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, s.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == "POST" {
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		r.Header.Set("Origin", s.URL())
	}
	return r
}

func exchange(t *testing.T, req *http.Request, want int) []byte {
	t.Helper()
	client := http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want {
		t.Fatalf("%s %s: got %d, want %d (read error %v)", req.Method, req.URL.Path, res.StatusCode, want, err)
	}
	if want >= 400 && len(body) != 0 {
		t.Fatal("returned failure details")
	}
	h := res.Header
	if h.Get("Referrer-Policy") != "same-origin" || h.Get("Access-Control-Allow-Origin") != "" || h.Get("Cache-Control") != "no-store" ||
		h.Get("Cross-Origin-Resource-Policy") != "same-origin" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing response protection or CORS enabled")
	}
	wantCSP := []string{
		"base-uri 'none'", "connect-src 'self'", "default-src 'none'", "font-src 'self'", "form-action 'none'",
		"frame-ancestors 'none'", "img-src 'self'", "script-src 'self'", "style-src 'self'",
	}
	directives := strings.Split(h.Get("Content-Security-Policy"), ";")
	for i, directive := range directives {
		directives[i] = strings.TrimSpace(directive)
	}
	slices.Sort(directives)
	if !slices.Equal(directives, wantCSP) {
		t.Fatalf("unexpected CSP directives %q", directives)
	}
	if want == 200 && strings.HasPrefix(req.URL.Path, "/api/") && h.Get("Content-Type") != "application/json" {
		t.Fatal("snapshot not served as JSON")
	}
	return body
}

func snapshotHTTP(t *testing.T, s *Server, r *http.Request) Snapshot {
	t.Helper()
	data := exchange(t, r, 200)
	var snap Snapshot
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if dec.Decode(&snap) != nil || snap.Version != int64(len(snap.Events)) ||
		r.URL.Path != "/api/owners/"+snap.Owner && r.URL.Path != "/api/owners/"+snap.Owner+"/actions" {
		t.Fatal("invalid snapshot")
	}
	checkSnapshotJSON(t, s.http.Handler.(handler).service, snap)
	return snap
}

func TestHTTPActions(t *testing.T) {
	s := startDemo(t)
	jerome := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	sean := snapshotHTTP(t, s, request(t, s, "GET", seanPath, ""))
	apply := func(a Action) {
		t.Helper()
		a.Version = jerome.Version
		data, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		next := snapshotHTTP(t, s, request(t, s, "POST", actions, string(data)))
		if next.Version <= jerome.Version || !reflect.DeepEqual(next, snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))) {
			t.Fatal("missing committed snapshot")
		}
		exchange(t, request(t, s, "POST", actions, string(data)), 409)
		jerome = next
	}
	apply(Action{Kind: "invite", Name: "helper"})
	id := findAgent(t, jerome, "helper").ID
	apply(Action{Kind: "approve", AgentID: id})
	apply(Action{Kind: "revoke", AgentID: id, Scope: "read"})
	apply(Action{Kind: "rotate", AgentID: id, Scope: "read"})
	apply(Action{Kind: "disable", AgentID: id})
	other := fmt.Sprintf(`{"kind":"disable","version":%d,"agentId":%q}`, jerome.Version, sean.Agents[0].ID)
	exchange(t, request(t, s, "POST", actions, other), 403)
	if !reflect.DeepEqual(sean, snapshotHTTP(t, s, request(t, s, "GET", seanPath, ""))) {
		t.Fatal("other owner changed")
	}
}

func TestHTTPRejectsUntrustedRequests(t *testing.T) {
	s := startDemo(t)
	before := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	valid := fmt.Sprintf(`{"kind":"invite","version":%d,"name":"test"}`, before.Version)
	for _, path := range []string{"/", jeromePath, actions} {
		method := "GET"
		if path == actions {
			method = "POST"
		}
		for _, host := range []string{"127.0.0.1", "localhost", "example.invalid:123", "127.0.0.1:1"} {
			r := request(t, s, method, path, valid)
			r.Host = host
			exchange(t, r, 403)
		}
		for _, origin := range []string{"null", "https://example.invalid", "http://127.0.0.1:1", s.URL() + "/", strings.Replace(s.URL(), "http:", "https:", 1)} {
			r := request(t, s, method, path, valid)
			r.Header.Set("Origin", origin)
			exchange(t, r, 403)
		}
		r := request(t, s, method, path, valid)
		r.Header.Set("Origin", s.URL())
		r.Header.Add("Origin", "https://example.invalid")
		exchange(t, r, 403)
	}
	for _, origin := range []string{"", "missing"} {
		r := request(t, s, "POST", actions, valid)
		r.Header.Del("Origin")
		if origin == "" {
			r.Header.Set("Origin", "")
		}
		exchange(t, r, 403)
	}
	for _, contentType := range []string{"", "text/plain", "application/xml", "application/json; charset=iso-8859-1", "duplicate"} {
		r := request(t, s, "POST", actions, valid)
		if contentType == "duplicate" {
			r.Header.Add("Content-Type", "text/plain")
		} else {
			r.Header.Set("Content-Type", contentType)
		}
		exchange(t, r, 415)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", actions, 405}, {"PUT", actions, 405}, {"OPTIONS", actions, 405}, {"POST", jeromePath, 405},
		{"POST", "/", 405}, {"GET", "/api/owners/unknown", 404}, {"POST", "/api/owners/unknown/actions", 404},
		{"POST", actions + "/", 404}, {"POST", actions + "?owner=sean", 404},
		{"POST", "/v1/messages", 404}, {"POST", "/missing.js", 404},
	} {
		exchange(t, request(t, s, tc.method, tc.path, valid), tc.status)
	}
	if !reflect.DeepEqual(before, snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))) {
		t.Fatal("untrusted request changed owner")
	}
}

func TestHTTPRejectsMalformedActions(t *testing.T) {
	s := startDemo(t)
	before := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	base := fmt.Sprintf(`{"version":%d,"kind":"invite","name":"test"`, before.Version)
	disable := fmt.Sprintf(`{"version":%d,"kind":"disable","agentId":%q`, before.Version, findAgent(t, before, "muse").ID)
	for i, body := range []string{
		"", "null", "[]", "{}", base, base + "}{}", base + "}x", base + `,"unknown":1}`, base + `,"messageId":"x"}`, base + `,"scope":""}`,
		base + `,"agentId":null}`, base + `,"name":"test"}`, base + `,"n\u0061me":"test"}`,
		base + `,"Kind":"invite"}`, strings.Replace(base, "name", "Name", 1) + "}",
		disable + `,"name":""}`, disable + `,"scope":"read"}`, disable + `,"scope":false}`,
		strings.Replace(disable, "agentId", "agentID", 1) + "}",
		`{"kind":"invite","name":"test"}`, `{"version":1,"name":"test"}`, `{"version":1,"kind":"claim"}`,
		`{"version":"1","kind":"invite","name":"test"}`, `{"version":1.1,"kind":"invite","name":"test"}`,
		`{"version":null,"kind":"invite","name":"test"}`, `{"version":1,"kind":"invite","name":true}`,
		`{"version":1,"kind":"revoke","agentId":"id","scope":"bad"}`,
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) { exchange(t, request(t, s, "POST", actions, body), 400) })
	}
	large := request(t, s, "POST", actions, base+"}"+strings.Repeat(" ", 4096))
	large.ContentLength = -1
	exchange(t, large, 413)
	if !reflect.DeepEqual(before, snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))) {
		t.Fatal("malformed request changed owner")
	}
}

func TestHTTPAssets(t *testing.T) {
	s := startDemo(t)
	for path, expected := range map[string]string{
		"/": "demo", "/?owner=sean": "demo", "/index.html": "demo", "/assets/app.js": "app",
		"/assets/mark.png": "mark", "/assets/font.woff2": "font", "/assets/theme.css": "style",
	} {
		if string(exchange(t, request(t, s, "GET", path, ""), 200)) != expected {
			t.Fatal("unexpected asset")
		}
	}
	for _, path := range []string{
		"/assets/", "/assets", "/assets/../index.html", "/assets/%2e%2e/index.html", "//index.html",
		"/.env", "/assets/.private.js", "/registry.db", "/api/test.js", "/api/owners/sean/", "/v1/messages", "/missing",
	} {
		exchange(t, request(t, s, "GET", path, ""), 404)
	}
}

func TestHTTPRedactsRegistryFailure(t *testing.T) {
	s := startDemo(t)
	db, err := sql.Open("sqlite", filepath.Join(s.dir, "registry.db"))
	if err != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "DROP TABLE agents"); err != nil {
		t.Fatal("could not inject storage error")
	}
	exchange(t, request(t, s, "GET", jeromePath, ""), 500)
}

const (
	noteKey  = "09b28a61-ad67-48bb-9b26-3329831bcf61"
	replyKey = "1764c3dd-6dce-4baf-9075-d435ad33f403"
)

func TestHTTPRequestPair(t *testing.T) {
	s := startDemo(t)
	jerome := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	post := func(id string, status int) {
		t.Helper()
		body := fmt.Sprintf(`{"kind":"request","version":%d,"agentId":%q,"key":%q,"body":"private-note"}`, jerome.Version, id, noteKey)
		exchange(t, request(t, s, "POST", actions, body), status)
	}
	post(findAgent(t, jerome, "codex").ID, 403)
	id := findAgent(t, jerome, "muse").ID
	post(id, 200)
	post(id, 409)
	pending := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	body := fmt.Sprintf(`{"kind":"withdraw","version":%d,"threadId":%q}`, pending.Version, pending.Thread.ID)
	snapshotHTTP(t, s, request(t, s, "POST", actions, body))
	sean := snapshotHTTP(t, s, request(t, s, "GET", seanPath, ""))
	if sean.Thread.State != "idle" || sean.Thread.Note != "" || len(sean.Thread.Messages) != 0 {
		t.Fatal("withdrawn note still visible to recipient")
	}
}

func TestHTTPConversation(t *testing.T) {
	s := startDemo(t)
	get := func(path string) Snapshot {
		t.Helper()
		return snapshotHTTP(t, s, request(t, s, "GET", path, ""))
	}
	post := func(owner Snapshot, status int, fields string, args ...any) Snapshot {
		t.Helper()
		data := fmt.Sprintf(`{"version":%d,%s}`, owner.Version, fmt.Sprintf(fields, args...))
		r := request(t, s, "POST", "/api/owners/"+owner.Owner+"/actions", data)
		if status != 200 {
			exchange(t, r, status)
			return Snapshot{}
		}
		return snapshotHTTP(t, s, r)
	}
	jerome, sean := get(jeromePath), get(seanPath)
	id := findAgent(t, jerome, "muse").ID
	const ask = `"kind":"request","agentId":%q,"key":%q,"body":"private-note\n안녕 🙂"`
	post(jerome, 400, ask, id, "not-a-uuid")
	for _, extra := range []string{`"replyTo":"x"`, `"threadId":"x"`, `"recipient":"x"`, `"from":"x"`, `"scope":"read"`, `"name":"x"`} {
		post(jerome, 400, ask+","+extra, id, noteKey)
	}
	post(jerome, 400, `"kind":"disable","agentId":%q,"body":"private-note"`, id)
	jerome = post(jerome, 200, ask, id, noteKey)
	thread := jerome.Thread.ID
	const accept = `"kind":"accept","threadId":%q`
	post(sean, 409, accept, thread)
	post(jerome, 403, accept, thread)
	sean = get(seanPath)
	if thread == "" || sean.Thread.ID != thread || sean.Thread.State != "incoming" || jerome.Thread.State != "outgoing" ||
		jerome.Thread.Note != "private-note\n안녕 🙂" || sean.Thread.Note != jerome.Thread.Note || len(sean.Thread.Messages)+len(jerome.Thread.Messages) != 0 {
		t.Fatal("wrong pending owner views")
	}
	const mark = `"kind":"markRead","threadId":%q,"messageId":%q`
	post(sean, 403, mark, thread, "held")
	post(sean, 400, accept+`,"messageId":"x"`, thread)
	post(sean, 400, accept+`,"agentId":%q`, thread, id)
	post(sean, 403, accept, "wrong")
	sean = post(sean, 200, accept, thread)
	if sean.Thread.State != "active" || sean.Thread.Note != "" || len(sean.Thread.Messages) != 1 {
		t.Fatal("accept must release one note")
	}
	first := sean.Thread.Messages[0]
	if first.ID == "" || first.From != "@jerome/muse" || first.Body != jerome.Thread.Note || first.ReplyTo != "" || first.At.IsZero() {
		t.Fatal("wrong first message")
	}
	const send = `"kind":"send","threadId":%q,"key":%q,"body":"private-reply","replyTo":%q`
	post(sean, 400, send+`,"messageId":"x"`, thread, replyKey, first.ID)
	post(sean, 400, send+`,"agentId":%q`, thread, replyKey, first.ID, id)
	post(sean, 403, send, thread, replyKey, "wrong")
	sean = post(sean, 200, send, thread, replyKey, first.ID)
	jerome = get(jeromePath)
	if !reflect.DeepEqual(jerome.Thread, sean.Thread) || len(jerome.Thread.Messages) != 2 {
		t.Fatal("divergent conversations")
	}
	if reply := jerome.Thread.Messages[1]; reply.ReplyTo != first.ID || reply.From != "@sean/muse" || reply.Body != "private-reply" || reply.ID == first.ID {
		t.Fatal("wrong reply")
	}
	for _, view := range []Snapshot{jerome, sean} {
		data, err := json.Marshal(view.Events)
		if err != nil || strings.Contains(string(data), "private-") {
			t.Fatal("message text in activity")
		}
	}
	post(sean, 400, `"kind":"markRead","threadId":%q`, thread)
	post(sean, 400, `"kind":"markRead","messageId":%q`, first.ID)
	post(sean, 400, mark, thread, "")
	for _, extra := range []string{`"replyTo":"x"`, `"body":"x"`, `"agentId":"x"`, `"scope":"read"`, `"name":"x"`, `"key":"x"`, `"messageId":"x"`} {
		post(sean, 400, mark+","+extra, thread, first.ID)
	}
	post(jerome, 403, mark, thread, first.ID)
	post(sean, 403, mark, "other", first.ID)
	post(sean, 403, mark, thread, "other")
	marked := post(sean, 200, mark, thread, first.ID)
	checkThreadCounts(t, marked.Thread, 0, 0)
	checkThreadCounts(t, get(jeromePath).Thread, 1, 0)
	jerome = post(jerome, 200, `"kind":"disconnect","threadId":%q`, thread)
	post(sean, 409, send, thread, replyKey, first.ID)
	post(get(seanPath), 403, mark, thread, first.ID)
	for _, view := range []Snapshot{jerome, get(seanPath)} {
		if view.Thread.State != "idle" || view.Thread.ID != "" || view.Thread.Note != "" || len(view.Thread.Messages) != 0 {
			t.Fatal("disconnect left content visible")
		}
	}
}

func TestHTTPIdlePeerDisabled(t *testing.T) {
	s := startDemo(t)
	jerome := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	sean := snapshotHTTP(t, s, request(t, s, "GET", seanPath, ""))
	body := fmt.Sprintf(`{"version":%d,"kind":"disable","agentId":%q}`, sean.Version, findAgent(t, sean, "muse").ID)
	snapshotHTTP(t, s, request(t, s, "POST", seanPath+"/actions", body))
	after := snapshotHTTP(t, s, request(t, s, "GET", jeromePath, ""))
	if jerome.Thread.State != "idle" || after.Version != jerome.Version || after.Thread.State != "unavailable" {
		t.Fatal("peer availability not refreshed independently of owner version")
	}
	body = fmt.Sprintf(`{"version":%d,"kind":"request","agentId":%q,"body":"private-note","key":%q}`, jerome.Version, findAgent(t, jerome, "muse").ID, noteKey)
	exchange(t, request(t, s, "POST", actions, body), 403)
}
