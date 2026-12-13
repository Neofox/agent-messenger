package dashboard

import (
	"agent-messenger/internal/identity"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func guestRequest(route, token, body string) *http.Request {
	r := clientRequest(route, token, body)
	r.URL.Path = strings.Replace(r.URL.Path, "/client/", "/guest/", 1)
	r.RequestURI = strings.Replace(r.RequestURI, "/client/", "/guest/", 1)
	return r
}

func TestGuestHTTP(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "alex", codes["alex"])
	b := ownerSession(t, h, "sam", codes["sam"])
	pico := approvedClient(t, h, "alex", "pico")
	before := viewAccount(t, h, a, alexPath, "")
	issue := before.action(`"kind":"guestPass","agentId":%q`, before.Agents[0].ID)
	checkResponse(t, h, b.request(actions, issue), 403)
	checkResponse(t, h, browser{}.request(actions, issue), 401)
	issued := viewAccount(t, h, a, actions, issue)
	if len(issued.Guests) != 1 || issued.Handoff == nil || issued.Handoff.Address != "@alex/pico" || issued.Handoff.PassID != issued.Guests[0].ID {
		t.Fatal("no pass")
	}
	secret := issued.Handoff.Secret
	const join = `{"consent":true,"host":"@alex/pico"}`
	for _, name := range []string{"Origin", "Cookie", "Referer", "X-Owner-Session", "Sec-Fetch-Site", "X-Agent-Client"} {
		req := guestRequest("join", secret, join)
		req.Header.Add(name, "bad")
		checkResponse(t, h, req, 403)
	}
	for _, body := range []string{"null", "{}", `{"host":"@alex/pico"}`, `{"host":"@alex/pico","consent":false}`, `{"consent":true,"consent":true,"host":"@alex/pico"}`, join[:len(join)-1] + `,"scope":"send"}`} {
		checkResponse(t, h, guestRequest("join", secret, body), 400)
	}
	checkResponse(t, h, guestRequest("join?secret", secret, join), 404)
	checkResponse(t, h, guestRequest("join", "", join), 401)
	checkResponse(t, h, guestRequest("join", pico.read, join), 403)
	w := checkResponse(t, h, guestRequest("join", secret, join), 200)
	var g identity.GuestPass
	if json.Unmarshal(w.Body.Bytes(), &g) != nil || g.Secret == "" || g.Code == "" || g.State != "waiting" {
		t.Fatal("claim")
	}
	checkResponse(t, h, guestRequest("join", secret, join), 403)
	checkResponse(t, h, guestRequest("inbox", g.Secret, "{}"), 403)
	checkResponse(t, h, clientRequest("threads", g.Secret, "{}"), 403)
	checkResponse(t, h, guestRequest("invite", g.Secret, "{}"), 404)
	const approve = `"kind":"approveGuest","passId":%q`
	checkResponse(t, h, a.request(actions, issued.action(approve, g.ID)), 409)
	current := viewAccount(t, h, a, alexPath, "")
	if current.Guests[0].Code != g.Code || current.Handoff != nil {
		t.Fatal("bad claim projection")
	}
	viewAccount(t, h, a, actions, current.action(approve, g.ID))
	for _, body := range []string{`{"key":"k","peer":"@sam/muse","body":"hello"}`, `{"key":"k","body":"ok","threadId":"a"}`, `{"key":"k","body":"ok","type":"approval"}`} {
		checkResponse(t, h, guestRequest("send", g.Secret, body), 400)
	}
	checkResponse(t, h, guestRequest("send", g.Secret, `{"key":"k","body":"hello"}`), 200)
	inbox := checkResponse(t, h, clientRequest("inbox", pico.read, "{}"), 200).Body.String()
	if !strings.Contains(inbox, g.Address) || strings.Contains(inbox, "hello") {
		t.Fatal("unexpected queue")
	}
	snap := checkResponse(t, h, a.request(alexPath, ""), 200).Body.String()
	if strings.Contains(snap, secret) || strings.Contains(snap, g.Secret) || strings.Contains(snap, g.Code) {
		t.Fatal("disclosed secret")
	}
	if info := checkResponse(t, h, guestRequest("status", g.Secret, "{}"), 200).Body.String(); strings.Contains(info, g.Secret) {
		t.Fatal("replayed key")
	}
	checkResponse(t, h, guestRequest("transfer", g.Secret, `{"consent":false}`), 400)
	ticket := checkResponse(t, h, guestRequest("transfer", g.Secret, `{"consent":true}`), 200)
	var data struct {
		Ticket string `json:"ticket"`
	}
	if json.Unmarshal(ticket.Body.Bytes(), &data) != nil || data.Ticket == "" {
		t.Fatal("ticket")
	}
	checkResponse(t, h, guestRequest("redeem", data.Ticket, join), 400)
	key := clientFixture().send
	digest := sha256.Sum256([]byte(key))
	redeem := join[:len(join)-1] + `,"keyDigest":"` + base64.RawURLEncoding.EncodeToString(digest[:]) + `"}`
	w = checkResponse(t, h, guestRequest("redeem", data.Ticket, redeem), 200)
	var next identity.GuestPass
	if json.Unmarshal(w.Body.Bytes(), &next) != nil || next.ID != g.ID || next.Secret != "" {
		t.Fatal("handoff")
	}
	checkResponse(t, h, guestRequest("leave", g.Secret, "{}"), 403)
	checkResponse(t, h, guestRequest("leave", key, "{}"), 200)
	checkResponse(t, h, guestRequest("status", key, "{}"), 403)
	after := viewAccount(t, h, a, alexPath, "")
	if len(after.Guests) != 0 || len(after.Clients) != 0 {
		t.Fatal("orphan")
	}
	checkResponse(t, h, a.request(actions, after.action(`"kind":"revokeGuest","passId":%q`, g.ID)), 403)
	checkResponse(t, h, a.request(actions, fmt.Sprintf(`{"kind":"guestPass","version":%d,"passId":%q}`, after.Version, g.ID)), 400)
}
