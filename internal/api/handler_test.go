package api

import (
	"bytes"
	"encoding/json"
	"log"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agent-messenger/internal/mailbox"
)

const (
	mailA = "test-mailbox-a"
	mailB = "test-mailbox-b"
	waitA = "test-notifications-a"
	waitB = "test-notifications-b"
)

func fixtureTokens() map[string]Principal {
	return map[string]Principal{
		mailA: {Agent: "a"},
		mailB: {Agent: "b"},
		waitA: {Agent: "a", WaitOnly: true},
		waitB: {Agent: "b", WaitOnly: true},
	}
}

func fixtureStore(t *testing.T) *mailbox.Store {
	t.Helper()
	store, err := mailbox.Open(filepath.Join(t.TempDir(), "mail.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func checkHTTP(t *testing.T, h http.Handler, method, path, data string, status int, want string, auth ...string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(data))
	for _, header := range auth {
		req.Header.Add("Authorization", header)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s: got %d, cache %q; want %d, no-store", method, path, w.Code, w.Header().Get("Cache-Control"), status)
	}
	if want == "" {
		if w.Body.Len() != 0 {
			t.Fatalf("%s %s: expected empty body, got %d bytes", method, path, w.Body.Len())
		}
		return
	}
	mediaType, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		t.Fatalf("%s %s: expected application/json, got %q", method, path, w.Header().Get("Content-Type"))
	}
	var gotJSON, wantJSON any
	if err := json.Unmarshal(w.Body.Bytes(), &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("%s %s: unexpected response shape or values", method, path)
	}
}

func payload(to, key, body string) string {
	data, err := json.Marshal(map[string]string{"to": to, "key": key, "body": body})
	if err != nil {
		panic(err)
	}
	return string(data)
}

func TestMailboxHTTP(t *testing.T) {
	var logs bytes.Buffer
	original := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(original) })

	store := fixtureStore(t)
	h := New(store, fixtureTokens(), Timing{})
	a, b := "Bearer "+mailA, "Bearer "+mailB
	const inbox = "/v1/inbox"
	const messages = "/v1/messages"
	const item = messages + "/1"
	const empty = `{"items":[]}`
	const pending = `{"items":[{"id":1,"from":"a"}]}`
	const body = "  Blue kite\n"
	data := payload("b", "trial-01", body)

	checkHTTP(t, h, "POST", messages, data, 403, "", "Bearer "+waitA)
	checkHTTP(t, h, "GET", inbox, "", 403, "", "Bearer "+waitB)
	checkHTTP(t, h, "GET", inbox, "", 401, "", a, b)
	checkHTTP(t, h, "GET", inbox, "", 200, empty, b)
	checkHTTP(t, h, "POST", messages, data, 201, `{"id":1}`, a)
	checkHTTP(t, h, "POST", messages, data, 200, `{"id":1}`, a)
	checkHTTP(t, h, "POST", messages, payload("b", "trial-01", "different"), 409, "", a)
	checkHTTP(t, h, "GET", item, "", 404, "", a)
	checkHTTP(t, h, "POST", item+"/ack", "", 404, "", a)
	checkHTTP(t, h, "GET", messages+"/99", "", 404, "", b)
	checkHTTP(t, h, "POST", messages+"/99/ack", "", 404, "", b)
	checkHTTP(t, h, "GET", item, "", 200, `{"id":1,"from":"a","body":"  Blue kite\n"}`, b)
	checkHTTP(t, h, "GET", inbox, "", 200, pending, b)
	checkHTTP(t, h, "POST", item+"/ack", "", 204, "", b)
	checkHTTP(t, h, "POST", item+"/ack", "", 204, "", b)
	checkHTTP(t, h, "GET", inbox, "", 200, empty, b)
	checkHTTP(t, h, "GET", item, "", 200, `{"id":1,"from":"a","body":"  Blue kite\n"}`, b)
	checkHTTP(t, h, "POST", messages, payload("a", "trial-01", "reply"), 201, `{"id":2}`, b)
	checkHTTP(t, h, "GET", inbox, "", 200, `{"items":[{"id":2,"from":"b"}]}`, a)
	checkHTTP(t, h, "GET", messages+"/2", "", 200, `{"id":2,"from":"b","body":"reply"}`, a)
	checkHTTP(t, h, "POST", messages+"/2/ack", "", 204, "", a)
	for _, route := range []struct{ method, path string }{
		{"GET", messages},
		{"POST", inbox},
		{"HEAD", item},
		{"GET", item + "/ack"},
	} {
		checkHTTP(t, h, route.method, route.path, "", 405, "", a)
	}
	for _, path := range []string{"/v1/unknown", "/v1//inbox", "/v1/inbox/", "/v1/../v1/inbox"} {
		checkHTTP(t, h, "GET", path, "", 404, "", a)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	checkHTTP(t, h, "POST", messages, data, 500, "", a)
	checkHTTP(t, h, "GET", inbox, "", 500, "", b)
	checkHTTP(t, h, "GET", item, "", 500, "", b)
	checkHTTP(t, h, "POST", item+"/ack", "", 500, "", b)
	for _, secret := range []string{mailA, mailB, waitA, waitB, "Blue kite", "different", "reply"} {
		if strings.Contains(logs.String(), secret) {
			t.Error("handler logged a credential or message body")
		}
	}
}

func TestMailboxAuth(t *testing.T) {
	tokens := fixtureTokens()
	tokens["test-outside"] = Principal{Agent: "c"}
	h := New(fixtureStore(t), tokens, Timing{})
	// Caller changes to the fixture must not grant privileges on a running server.
	tokens[waitA] = Principal{Agent: "a"}
	a, b := "Bearer "+mailA, "Bearer "+mailB
	checkHTTP(t, h, "POST", "/v1/messages", payload("b", "seed", "pending"), 201, `{"id":1}`, a)
	for _, route := range []struct{ method, path, data string }{
		{"POST", "/v1/messages", payload("a", "extra", "extra")},
		{"GET", "/v1/inbox", ""},
		{"GET", "/v1/messages/1", ""},
		{"POST", "/v1/messages/1/ack", ""},
	} {
		for _, headers := range [][]string{nil, {""}, {"Bearer"}, {"Bearer "}, {"Basic " + mailB},
			{"Bearer unknown"}, {"Bearer " + mailB + " trailing"}, {b, b}, {a, b}, {a + ", " + b}, {"Bearer test-outside"}} {
			checkHTTP(t, h, route.method, route.path, route.data, 401, "", headers...)
		}
		for _, token := range []string{waitA, waitB} {
			checkHTTP(t, h, route.method, route.path, route.data, 403, "", "Bearer "+token)
		}
	}
	checkHTTP(t, h, "GET", "/v1/inbox", "", 200, `{"items":[]}`, a)
	checkHTTP(t, h, "GET", "/v1/inbox", "", 200, `{"items":[{"id":1,"from":"a"}]}`, b)
}

func TestMailboxInput(t *testing.T) {
	h := New(fixtureStore(t), fixtureTokens(), Timing{})
	a, b := "Bearer "+mailA, "Bearer "+mailB
	const send = "/v1/messages"
	base := payload("b", "x", "ok")
	for name, data := range map[string]string{
		"forged sender":   `{"from":"b","to":"b","key":"x","body":"ok"}`,
		"sender field":    `{"sender":"b","to":"b","key":"x","body":"ok"}`,
		"extra":           `{"to":"b","key":"x","body":"ok","more":1}`,
		"duplicate":       `{"to":"b","key":"x","bo\u0064y":"ok","body":"again"}`,
		"case":            `{"To":"b","key":"x","body":"ok"}`,
		"two values":      base + base,
		"malformed":       `{"to":`,
		"array":           `["to","b"]`,
		"trailing":        base + "!",
		"missing key":     `{"to":"b","body":"ok"}`,
		"null":            `{"to":"b","key":"x","body":null}`,
		"number":          `{"to":"b","key":1,"body":"ok"}`,
		"nested":          `{"to":"b","key":"x","body":{}}`,
		"invalid utf8":    strings.Replace(base, "ok", "\xff", 1),
		"self":            payload("a", "x", "ok"),
		"unknown":         payload("c", "x", "ok"),
		"empty to":        payload("", "x", "ok"),
		"blank":           payload("b", "x", " \t\n\u2003"),
		"empty body":      payload("b", "x", ""),
		"empty key":       payload("b", "", "ok"),
		"long key":        payload("b", strings.Repeat("x", 65), "ok"),
		"key punctuation": payload("b", "x!", "ok"),
		"body too long":   payload("b", "x", strings.Repeat("é", 2048)+"x"),
	} {
		t.Run(name, func(t *testing.T) { checkHTTP(t, h, "POST", send, data, 400, "", a) })
	}
	checkHTTP(t, h, "POST", send, strings.Repeat("!", 16385), 413, "", a)
	checkHTTP(t, h, "GET", "/v1/inbox", "", 200, `{"items":[]}`, b)
	checkHTTP(t, h, "POST", send, base+strings.Repeat(" ", 16384-len(base)), 201, `{"id":1}`, a)
	body := strings.Repeat("é", 2048)
	checkHTTP(t, h, "POST", send, payload("b", strings.Repeat("A_7-", 16), body), 201, `{"id":2}`, a)
	checkHTTP(t, h, "GET", send+"/2", "", 200, `{"id":2,"from":"a","body":"`+body+`"}`, b)
	for _, id := range []string{"x", "0", "-1", "+1", "1.2", "9223372036854775808"} {
		checkHTTP(t, h, "GET", send+"/"+id, "", 400, "", b)
		checkHTTP(t, h, "POST", send+"/"+id+"/ack", "", 400, "", b)
	}
}

func TestMailboxUnicode(t *testing.T) {
	a, b := "Bearer "+mailA, "Bearer "+mailB
	const send = "/v1/messages"
	const prefix = `{"to":"b","key":"unicode","body":"`
	for name, escape := range map[string]string{"lone high": `\ud800`, "lone low": `\udc00`} {
		t.Run(name, func(t *testing.T) {
			h := New(fixtureStore(t), fixtureTokens(), Timing{})
			data := prefix + escape + `"}`
			checkHTTP(t, h, "POST", send, data, 400, "", a)
			checkHTTP(t, h, "GET", "/v1/inbox", "", 200, `{"items":[]}`, b)
			checkHTTP(t, h, "POST", send, payload("b", "unicode", "\uFFFD"), 201, `{"id":1}`, a)
			checkHTTP(t, h, "POST", send, data, 400, "", a)
		})
	}
	for _, tc := range []struct{ name, encoded, want string }{
		{"surrogate pair", `\ud83d\ude00`, "😀"},
		{"replacement character", "\uFFFD", "\uFFFD"},
		{"literal backslash", `\\ud800`, `\\ud800`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(fixtureStore(t), fixtureTokens(), Timing{})
			checkHTTP(t, h, "POST", send, prefix+tc.encoded+`"}`, 201, `{"id":1}`, a)
			checkHTTP(t, h, "GET", send+"/1", "", 200, `{"id":1,"from":"a","body":"`+tc.want+`"}`, b)
		})
	}
}
