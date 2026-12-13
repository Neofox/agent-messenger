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

func TestGuestPage(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "alex", codes["alex"])
	approvedClient(t, h, "alex", "iris")
	before := viewAccount(t, h, a, alexPath, "")
	issued := viewAccount(t, h, a, actions, before.action(`"kind":"guestPass","agentId":%q`, before.Agents[0].ID))
	key := issued.Handoff.Secret
	h.service.guestOrigin = "https://room.example"
	proxy := newGuestIngress("room.example", h.service)
	check := func(req *http.Request, status int) string {
		t.Helper()
		req.Host = "room.example"
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != status || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Access-Control-Allow-Origin") != "" || strings.Contains(rec.Body.String(), key) {
			t.Fatalf("%s returned %d, want %d and safe response", req.URL.Path, rec.Code, status)
		}
		return rec.Body.String()
	}
	for _, path := range []string{"/guest", "/guest.js", "/guest.css"} {
		body := check(httptest.NewRequest("GET", path, nil), 200)
		if len(body) == 0 || strings.Contains(body, "@alex/iris") {
			t.Fatal("invalid public asset")
		}
		check(httptest.NewRequest("GET", path+"?a=b", nil), 404)
	}
	for _, path := range []string{"/guest/", "/guest.html", "/guest/../guest", "/guest/%63laim"} {
		check(httptest.NewRequest("GET", path, nil), 404)
	}
	claim := func(consent bool) *http.Request {
		r := httptest.NewRequest("POST", "/guest/claim", strings.NewReader(fmt.Sprintf(`{"host":"@alex/iris","consent":%t}`, consent)))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://room.example")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		return r
	}
	bad := claim(true)
	bad.Header.Del("Origin")
	check(bad, 403)
	for name, value := range map[string]string{"Origin": "https://wrong.example", "Cookie": "session=fake", "Sec-Fetch-Site": "cross-site", "X-Owner-Session": "fake", "X-Agent-Client": "1"} {
		r := claim(true)
		r.Header.Set(name, value)
		check(r, 403)
	}
	dup := claim(true)
	dup.Header.Add("Origin", dup.Header.Get("Origin"))
	check(dup, 403)
	check(claim(false), 400)
	var waiting identity.GuestPass
	if err := json.Unmarshal([]byte(check(claim(true), 200)), &waiting); err != nil || waiting.State != "waiting" || waiting.Secret == "" || waiting.Code == "" {
		t.Fatal("missing private guest handoff")
	}
	check(claim(true), 403)
	check(guestRequest("inbox", waiting.Secret, "{}"), 403)
	if strings.Contains(check(guestRequest("status", waiting.Secret, "{}"), 200), waiting.Secret) {
		t.Fatal("secret repeated")
	}
	check(guestRequest("leave", waiting.Secret, "{}"), 200)
	check(guestRequest("status", waiting.Secret, "{}"), 403)
}
