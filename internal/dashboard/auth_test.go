package dashboard

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

const (
	authHost    = "localhost:9123"
	origin      = "http://" + authHost
	beginPath   = "/api/auth/begin"
	finishPath  = "/api/auth/finish"
	logoutPath  = "/api/auth/logout"
	sessionPath = "/api/session"
)

func TestDemoSession(t *testing.T) {
	s := startDemo(t)
	body := exchange(t, request(t, s, "GET", sessionPath, ""), 200)
	if strings.TrimSpace(string(body)) != `{"mode":"demo"}` {
		t.Fatal("unexpected demo session")
	}
	exchange(t, request(t, s, "POST", beginPath, "{}"), 404)
}

func accountHandler(t *testing.T) (handler, map[string]string) {
	t.Helper()
	h, codes, _ := accountFixture(t)
	return h, codes
}

func accountFixture(t *testing.T) (handler, map[string]string, string) {
	t.Helper()
	registry, path := testRegistry(t)
	s, err := newProfileService(t.Context(), registry, "jerome", "sean")
	if err != nil {
		t.Fatal(err)
	}
	a, codes, err := newAccounts(s, authHost)
	if err != nil || len(codes) != 2 || codes["jerome"] == codes["sean"] {
		t.Fatal("account setup failed")
	}
	return handler{host: authHost, service: s, accounts: a}, codes, path
}

type browser struct {
	cookie *http.Cookie
	id     string
	flowID string
}

func (b browser) request(path, body string) *http.Request {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = authHost
	if path == beginPath {
		r.AddCookie(&http.Cookie{Name: "__Host-check-9123", Value: "1"})
	}
	if method == "POST" {
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
	}
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	if b.flowID != "" {
		r.Header.Set("X-Owner-Flow", b.flowID)
	}
	if b.id != "" {
		r.Header.Set("X-Owner-Session", b.id)
	}
	return r
}

func checkResponse(t *testing.T, h handler, r *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || want >= 400 && w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s expected %d, got %d or unsafe response", r.URL.Path, want, w.Code)
	}
	return w
}

func TestAccountsHTTPBoundary(t *testing.T) {
	h, codes := accountHandler(t)
	for _, host := range []string{"localhost", "127.0.0.1:9123", "localhost:0", "localhost:80", "localhost:65536", "localhost:9123/"} {
		if _, _, err := newAccounts(h.service, host); err == nil {
			t.Fatal("accepted invalid host")
		}
	}
	b := browser{}
	checkSession(t, checkResponse(t, h, b.request(sessionPath, ""), 200), "", "")
	for _, r := range []*http.Request{b.request(jeromePath, ""), b.request(actions, "{}"), b.request(logoutPath, "{}")} {
		checkResponse(t, h, r, 401)
	}
	start := setupBody(codes["jerome"])
	r := b.request(beginPath, start)
	r.Host = "127.0.0.1:9123"
	checkResponse(t, h, r, 403)
	misconfigured := h
	misconfigured.host = r.Host
	r.Header.Set("Origin", "http://"+r.Host)
	checkResponse(t, misconfigured, r, 403)
	for _, value := range []string{"", "http://localhost:9124", origin + "/"} {
		r = b.request(beginPath, start)
		r.Header.Set("Origin", value)
		checkResponse(t, h, r, 403)
	}
	for _, body := range []string{start + "{}", strings.Replace(start, "owner", "Owner", 1), `{"owner":"jerome","kind":"login","code":null}`, `{"kind":"setup","kind":"setup"}`, strings.Replace(start, "}", `,"sessionId":"fake"}`, 1)} {
		checkResponse(t, h, b.request(beginPath, body), 400)
	}
	for _, body := range []string{setupBody(codes["sean"]), `{"owner":"jerome","kind":"login"}`, strings.Replace(start, "setup", "recover", 1)} {
		checkResponse(t, h, b.request(beginPath, body), 401)
	}
	r = b.request(beginPath, start)
	r.Header.Set("Content-Type", "text/plain")
	checkResponse(t, h, r, 415)
	checkResponse(t, h, b.request(beginPath, start+strings.Repeat(" ", 4096)), 413)
}

func setupBody(code string) string {
	return fmt.Sprintf(`{"kind":"setup","owner":"jerome","code":%q}`, code)
}

type options struct {
	FlowID, RecoveryCode string
	PublicKey            struct {
		Timeout                                        int
		Challenge, Attestation, UserVerification, RpID string
		RP, User                                       struct{ ID string }
		AuthenticatorSelection                         struct{ ResidentKey, UserVerification string }
		ExcludeCredentials, AllowCredentials           []struct{ ID string }
	}
}

func secureCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(c.Value)
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Domain != "" || c.Path != "/" || !strings.Contains(c.Name, "9123") || err != nil || len(raw) != 32 {
			t.Fatal("unsafe cookie")
		}
		return c
	}
	t.Fatal("missing cookie")
	return nil
}

func startFlow(t *testing.T, h handler, body string) (browser, options) {
	t.Helper()
	w := checkResponse(t, h, browser{}.request(beginPath, body), 200)
	var o options
	if json.Unmarshal(w.Body.Bytes(), &o) != nil || o.PublicKey.Challenge == "" {
		t.Fatal("missing challenge")
	}
	return browser{cookie: secureCookie(t, w), flowID: o.FlowID}, o
}

func checkSession(t *testing.T, w *httptest.ResponseRecorder, owner, id string) {
	t.Helper()
	var fields map[string]string
	if json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != 3 || fields["mode"] != "accounts" || fields["owner"] != owner || fields["sessionId"] != id {
		t.Fatal("unexpected session response")
	}
}

func finishFlow(t *testing.T, h handler, flow browser, body string) browser {
	t.Helper()
	w := checkResponse(t, h, flow.request(finishPath, body), 200)
	c := secureCookie(t, w)
	var view struct{ SessionID string }
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || view.SessionID == "" || c.Value == view.SessionID || c.Name == flow.cookie.Name {
		t.Fatal("invalid session binding")
	}
	checkSession(t, w, "jerome", view.SessionID)
	return browser{cookie: c, id: view.SessionID}
}

// An ephemeral test authenticator. Only the verifier receives credential JSON.
type testKey struct {
	key ed25519.PrivateKey
	id  []byte
}

func newKey(t *testing.T) testKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("key generation failed")
	}
	return testKey{key, key.Public().(ed25519.PublicKey)}
}

func cborData(t *testing.T, v any) []byte {
	t.Helper()
	data, err := webauthncbor.Marshal(v)
	if err != nil {
		t.Fatal("invalid test fixture")
	}
	return data
}

var encodeID = base64.RawURLEncoding.EncodeToString

func (k testKey) credential(t *testing.T, o options, clientOrigin, userID string, counter uint32) string {
	t.Helper()
	create := o.PublicKey.User.ID != ""
	typ, flags := "webauthn.get", byte(0x05)
	if create {
		typ, flags = "webauthn.create", 0x45
	}
	client := []byte(fmt.Sprintf(`{"type":%q,"challenge":%q,"origin":%q}`, typ, o.PublicKey.Challenge, clientOrigin))
	rp := sha256.Sum256([]byte("localhost"))
	data := binary.BigEndian.AppendUint32(append(rp[:], flags), counter)
	response := map[string]string{"clientDataJSON": encodeID(client)}
	extensions := "{}"
	if create {
		data = append(data, make([]byte, 16)...)
		data = binary.BigEndian.AppendUint16(data, uint16(len(k.id)))
		data = append(data, k.id...)
		data = append(data, cborData(t, map[int]any{1: 1, 3: -8, -1: 6, -2: k.id})...)
		response["attestationObject"] = encodeID(cborData(t, map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data}))
		extensions = `{"credProps":{"rk":true}}`
	} else {
		hash := sha256.Sum256(client)
		response["userHandle"] = userID
		response["authenticatorData"] = encodeID(data)
		response["signature"] = encodeID(ed25519.Sign(k.key, append(data, hash[:]...)))
	}
	raw, _ := json.Marshal(response)
	return fmt.Sprintf(`{"type":"public-key","id":%q,"rawId":%q,"response":%s,"clientExtensionResults":%s}`, encodeID(k.id), encodeID(k.id), raw, extensions)
}

func TestSecureCookiePreflight(t *testing.T) {
	h, codes := accountHandler(t)
	w := checkResponse(t, h, browser{}.request(sessionPath, ""), 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing anonymous preflight")
	}
	c := cookies[0]
	if c.Value != "1" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || !strings.Contains(c.Name, "9123") {
		t.Fatal("invalid preflight")
	}
	r := browser{}.request(beginPath, setupBody(codes["jerome"]))
	r.Header.Del("Cookie")
	checkResponse(t, h, r, 428)
	r.AddCookie(c)
	checkResponse(t, h, r, 200)
	checkResponse(t, h, browser{cookie: c}.request(jeromePath, ""), 401)
}

func TestOneUseFlowAndSetupExpiry(t *testing.T) {
	h, codes := accountHandler(t)
	now := time.Now()
	h.accounts.now = func() time.Time { return now }
	start := setupBody(codes["jerome"])
	key := newKey(t)
	for _, failure := range []string{"origin", "oversized", "badJSON", "nonResident", "wrongOperation", "cookie", "expired", "setupExpired"} {
		if failure == "setupExpired" {
			now = now.Add(9 * time.Minute)
		}
		flow, o := startFlow(t, h, start)
		valid := key.credential(t, o, origin, "", 0)
		switch failure {
		case "origin":
			checkResponse(t, h, flow.request(finishPath, key.credential(t, o, origin+"/", "", 0)), 401)
		case "oversized":
			checkResponse(t, h, flow.request(finishPath, valid+strings.Repeat(" ", 64<<10)), 413)
		case "badJSON":
			checkResponse(t, h, flow.request(finishPath, strings.Replace(valid, "{", `{"owner":"jerome",`, 1)), 401)
		case "nonResident":
			checkResponse(t, h, flow.request(finishPath, strings.Replace(valid, `"rk":true`, `"rk":false`, 1)), 401)
		case "wrongOperation":
			id := o.PublicKey.User.ID
			o.PublicKey.User.ID = ""
			checkResponse(t, h, flow.request(finishPath, key.credential(t, o, origin, id, 1)), 401)
		case "cookie":
			checkResponse(t, h, browser{}.request(finishPath, valid), 401)
			_, other := startFlow(t, h, start)
			checkResponse(t, h, flow.request(finishPath, key.credential(t, other, origin, "", 0)), 401)
		case "expired":
			now = now.Add(5 * time.Minute)
		case "setupExpired":
			now = now.Add(1 * time.Minute)
		}
		checkResponse(t, h, flow.request(finishPath, valid), 401)
	}
	checkResponse(t, h, browser{}.request(beginPath, start), 401)
}

func TestBoundedFlows(t *testing.T) {
	h, codes := accountHandler(t)
	now := time.Now()
	h.accounts.now = func() time.Time { return now }
	body := setupBody(codes["jerome"])
	for range 128 {
		startFlow(t, h, body)
	}
	checkResponse(t, h, browser{}.request(beginPath, body), 429)
	now = now.Add(5 * time.Minute)
	startFlow(t, h, body)
}

func TestOwnerSessionAndLogout(t *testing.T) {
	h, codes := accountHandler(t)
	start := setupBody(codes["jerome"])
	flow, o := startFlow(t, h, start)
	opts := o.PublicKey
	raw, err := base64.RawURLEncoding.DecodeString(o.RecoveryCode)
	if err != nil || len(raw) != 32 || o.RecoveryCode == codes["jerome"] || opts.User.ID == "" || opts.User.ID == encodeID([]byte("jerome")) || opts.RP.ID != "localhost" || opts.Attestation != "none" ||
		opts.AuthenticatorSelection.UserVerification != "required" || opts.AuthenticatorSelection.ResidentKey != "required" {
		t.Fatal("missing registration protections")
	}
	body := newKey(t).credential(t, o, origin, "", 0)
	b := finishFlow(t, h, flow, body)
	checkResponse(t, h, flow.request(finishPath, body), 401)
	checkResponse(t, h, browser{}.request(beginPath, start), 401)
	checkSession(t, checkResponse(t, h, browser{cookie: b.cookie}.request(sessionPath, ""), 200), "jerome", b.id)
	checkResponse(t, h, b.request(seanPath, ""), 403)
	checkResponse(t, h, b.request(seanPath+"/actions", "{}"), 403)
	for _, bad := range []browser{{id: b.id}, {cookie: b.cookie}, {cookie: b.cookie, id: "old"}} {
		checkResponse(t, h, bad.request(jeromePath, ""), 401)
		checkResponse(t, h, bad.request(actions, "{}"), 401)
		checkResponse(t, h, bad.request(logoutPath, "{}"), 401)
	}
	w := checkResponse(t, h, b.request(jeromePath, ""), 200)
	var snap Snapshot
	if json.Unmarshal(w.Body.Bytes(), &snap) != nil || snap.Owner != "jerome" {
		t.Fatal("missing owner")
	}
	action := fmt.Sprintf(`{"version":%d,"kind":"invite","name":"helper"}`, snap.Version)
	checkResponse(t, h, b.request(actions, action+strings.Repeat(" ", 4096)), 413)
	checkResponse(t, h, b.request(actions, action), 200)
	checkResponse(t, h, b.request(logoutPath, "null"), 400)
	logout := checkResponse(t, h, b.request(logoutPath, "{}"), 200)
	checkSession(t, logout, "", "")
	// A persisted session may outlive the browser-session preflight marker.
	login := browser{}.request(beginPath, `{"kind":"login","owner":"jerome"}`)
	login.Header.Del("Cookie")
	for _, c := range logout.Result().Cookies() {
		if c.MaxAge >= 0 {
			login.AddCookie(c)
		}
	}
	checkResponse(t, h, login, 200)
	checkSession(t, checkResponse(t, h, b.request(sessionPath, ""), 200), "", "")
	checkResponse(t, h, b.request(jeromePath, ""), 401)
	checkResponse(t, h, b.request(logoutPath, "{}"), 401)
}

func TestLoginAndRecovery(t *testing.T) {
	h, codes := accountHandler(t)
	key := newKey(t)
	setup, o := startFlow(t, h, setupBody(codes["jerome"]))
	first := finishFlow(t, h, setup, key.credential(t, o, origin, "", 0))
	user := o.PublicKey.User.ID
	const login = `{"kind":"login","owner":"jerome"}`
	auth := func(k testKey, id string, n uint32) (browser, string) {
		t.Helper()
		flow, opts := startFlow(t, h, login)
		pk := opts.PublicKey
		if opts.RecoveryCode != "" || pk.RpID != "localhost" || pk.UserVerification != "required" || len(pk.AllowCredentials) != 1 || pk.AllowCredentials[0].ID != encodeID(key.id) {
			t.Fatal("invalid named login options")
		}
		return flow, k.credential(t, opts, origin, id, n)
	}
	wrong := newKey(t)
	wrong.id = key.id
	flow, body := auth(wrong, user, 1)
	checkResponse(t, h, flow.request(finishPath, body), 401)
	flow, body = auth(key, encodeID([]byte("sean")), 1)
	checkResponse(t, h, flow.request(finishPath, body), 401)
	flow, body = auth(key, user, 1)
	second := finishFlow(t, h, flow, body)
	flow, body = auth(key, user, 1)
	checkResponse(t, h, flow.request(finishPath, body), 401)
	checkResponse(t, h, browser{cookie: first.cookie, id: second.id}.request(jeromePath, ""), 401)
	recoverBody := strings.Replace(setupBody(o.RecoveryCode), "setup", "recover", 1)
	checkResponse(t, h, browser{}.request(beginPath, strings.Replace(recoverBody, "jerome", "sean", 1)), 401)
	bad, old := startFlow(t, h, recoverBody)
	checkResponse(t, h, bad.request(finishPath, key.credential(t, old, origin, "", 0)), 401)
	checkResponse(t, h, first.request(jeromePath, ""), 200)
	pending, assertion := auth(key, user, 2)
	replace, next := startFlow(t, h, recoverBody)
	if next.RecoveryCode == "" || next.RecoveryCode == o.RecoveryCode || next.PublicKey.User.ID != user || len(next.PublicKey.ExcludeCredentials) != 1 || next.PublicKey.ExcludeCredentials[0].ID != encodeID(key.id) {
		t.Fatal("unsafe recovery options")
	}
	current := finishFlow(t, h, replace, newKey(t).credential(t, next, origin, "", 0))
	checkResponse(t, h, pending.request(finishPath, assertion), 401)
	checkResponse(t, h, browser{}.request(beginPath, recoverBody), 401)
	for _, b := range []browser{first, second} {
		checkResponse(t, h, b.request(jeromePath, ""), 401)
	}
	checkResponse(t, h, current.request(jeromePath, ""), 200)
	_, fresh, err := newAccounts(h.service, authHost)
	if err != nil || len(fresh) != 1 || fresh["sean"] == "" || fresh["sean"] == codes["sean"] {
		t.Fatal("wrong setup codes on restart")
	}
}

func TestCompetingSetupsCommitOnce(t *testing.T) {
	h, codes := accountHandler(t)
	begin := setupBody(codes["jerome"])
	var reqs []*http.Request
	for range 2 {
		flow, o := startFlow(t, h, begin)
		body := newKey(t).credential(t, o, origin, "", 0)
		reqs = append(reqs, flow.request(finishPath, body), flow.request(finishPath, body))
	}
	results := make(chan int, len(reqs))
	for _, r := range reqs {
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	var successes int
	for range reqs {
		switch <-results {
		case 200:
			successes++
		case 401:
		default:
			t.Error("unexpected completion status")
		}
	}
	if successes != 1 {
		t.Fatal("expected one winning completion")
	}
}

func TestSetupGrantExpiresDuringCompletion(t *testing.T) {
	h, codes := accountHandler(t)
	now := time.Now().Add(14 * time.Minute)
	h.accounts.now = func() time.Time { return now }
	flow, o := startFlow(t, h, setupBody(codes["jerome"]))
	r := flow.request(finishPath, newKey(t).credential(t, o, origin, "", 0))
	r.Body = &onFirstRead{ReadCloser: r.Body, run: func() { now = now.Add(time.Minute) }}
	checkResponse(t, h, r, 401)
}

type onFirstRead struct {
	io.ReadCloser
	run func()
}

func (b *onFirstRead) Read(p []byte) (int, error) {
	if b.run != nil {
		b.run()
		b.run = nil
	}
	return b.ReadCloser.Read(p)
}

func TestLogoutOvertakesDelayedAction(t *testing.T) {
	h, codes := accountHandler(t)
	flow, o := startFlow(t, h, setupBody(codes["jerome"]))
	b := finishFlow(t, h, flow, newKey(t).credential(t, o, origin, "", 0))
	before := readOwner(t, h.service, "jerome")
	r := b.request(actions, fmt.Sprintf(`{"version":%d,"kind":"invite","name":"late"}`, before.Version))
	r.Body = &onFirstRead{ReadCloser: r.Body, run: func() {
		done := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, b.request(logoutPath, "{}"))
			done <- w.Code
		}()
		select {
		case status := <-done:
			if status != 200 {
				t.Fatal("logout failed")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("logout blocked on action input")
		}
	}}
	checkResponse(t, h, r, 401)
	if readOwner(t, h.service, "jerome").Version != before.Version {
		t.Fatal("late action committed")
	}
}

func TestSetupRemainingTime(t *testing.T) {
	h, codes := accountHandler(t)
	h.accounts.now = func() time.Time { return h.accounts.setupExpires.Add(-5 * time.Second) }
	_, o := startFlow(t, h, setupBody(codes["jerome"]))
	if o.PublicKey.Timeout != 5000 {
		t.Fatalf("setup prompt allowed %d ms with 5 seconds remaining", o.PublicKey.Timeout)
	}
}

func TestRegistryFailureIsNotSignout(t *testing.T) {
	h, codes := accountHandler(t)
	key := newKey(t)
	setup, o := startFlow(t, h, setupBody(codes["jerome"]))
	signedIn := finishFlow(t, h, setup, key.credential(t, o, origin, "", 0))
	login := `{"kind":"login","owner":"jerome"}`
	flow, opts := startFlow(t, h, login)
	valid := key.credential(t, opts, origin, o.PublicKey.User.ID, 1)
	if err := h.accounts.registry.Close(); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*http.Request{
		signedIn.request(sessionPath, ""), signedIn.request(jeromePath, ""),
		signedIn.request(actions, "{}"), signedIn.request(logoutPath, "{}"),
		browser{}.request(beginPath, login), flow.request(finishPath, valid),
	} {
		t.Run(r.Method+r.URL.Path, func(t *testing.T) {
			checkResponse(t, h, r, 500)
		})
	}
}

func TestOverlappingTabsShareCookieJar(t *testing.T) {
	h, codes := accountHandler(t)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Model Chromium's secure localhost exception for this in-memory jar.
	host := &url.URL{Scheme: "https", Host: authHost, Path: "/"}
	begin := func(owner string) options {
		body := strings.Replace(setupBody(codes[owner]), "jerome", owner, 1)
		w := checkResponse(t, h, browser{}.request(beginPath, body), 200)
		jar.SetCookies(host, w.Result().Cookies())
		var o options
		if json.Unmarshal(w.Body.Bytes(), &o) != nil {
			t.Fatal("invalid challenge")
		}
		return o
	}
	first, second := begin("jerome"), begin("sean")
	for _, o := range []options{first, second} {
		r := browser{flowID: o.FlowID}.request(finishPath, newKey(t).credential(t, o, origin, "", 0))
		for _, c := range jar.Cookies(host) {
			r.AddCookie(c)
		}
		w := checkResponse(t, h, r, 200)
		jar.SetCookies(host, w.Result().Cookies())
	}
}

func TestFlowRequiresMatchingCookieAndSelector(t *testing.T) {
	h, codes := accountHandler(t)
	flow, o := startFlow(t, h, setupBody(codes["jerome"]))
	other, second := startFlow(t, h, setupBody(codes["jerome"]))
	body := newKey(t).credential(t, o, origin, "", 0)
	checkResponse(t, h, browser{cookie: flow.cookie}.request(finishPath, body), 401)
	checkResponse(t, h, browser{flowID: o.FlowID}.request(finishPath, body), 401)
	r := flow.request(finishPath, body)
	r.Header.Add("X-Owner-Flow", second.FlowID)
	checkResponse(t, h, r, 401)
	swapped := &http.Cookie{Name: other.cookie.Name, Value: flow.cookie.Value}
	checkResponse(t, h, browser{cookie: swapped, flowID: second.FlowID}.request(finishPath, body), 401)
	finishFlow(t, h, flow, body)
}

func TestPasskeyManagement(t *testing.T) {
	h, codes := accountHandler(t)
	first, second := newKey(t), newKey(t)
	flow, initial := startFlow(t, h, setupBody(codes["jerome"]))
	b := finishFlow(t, h, flow, first.credential(t, initial, origin, "", 0))
	const manage = "/api/auth/passkeys"
	const add = `{"kind":"add"}`
	checkResponse(t, h, browser{}.request(manage, add), 401)
	checkResponse(t, h, b.request(manage, `{"kind":"add","owner":"sean"}`), 400)
	checkResponse(t, h, b.request(beginPath, `{"kind":"add","owner":"jerome"}`), 400)
	checkResponse(t, h, b.request(manage, `{"kind":"remove","target":"1"}`), 401)
	challenge := func(w *httptest.ResponseRecorder) (browser, options) {
		t.Helper()
		var o options
		if json.Unmarshal(w.Body.Bytes(), &o) != nil || o.FlowID == "" || o.PublicKey.Challenge == "" || o.RecoveryCode != "" {
			t.Fatal("invalid management challenge")
		}
		return browser{cookie: secureCookie(t, w), flowID: o.FlowID}, o
	}
	finish := func(session, f browser, opts options, key testKey, counter uint32, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := session.request(finishPath, key.credential(t, opts, origin, initial.PublicKey.User.ID, counter))
		r.AddCookie(f.cookie)
		r.Header.Set("X-Owner-Flow", f.flowID)
		return checkResponse(t, h, r, status)
	}
	beginAdd := func() (browser, options) {
		t.Helper()
		return challenge(checkResponse(t, h, b.request(manage, add), 200))
	}
	verify, opts := beginAdd()
	if len(opts.PublicKey.AllowCredentials) != 1 || opts.PublicKey.AllowCredentials[0].ID != encodeID(first.id) {
		t.Fatal("additional registration must require an existing credential")
	}
	finish(b, verify, opts, second, 1, 401)
	verify, opts = beginAdd()
	enroll, next := challenge(finish(b, verify, opts, first, 1, 200))
	if next.PublicKey.User.ID != initial.PublicKey.User.ID || len(next.PublicKey.ExcludeCredentials) != 1 {
		t.Fatal("registration missing user or exclusions")
	}
	finish(browser{}, enroll, next, second, 0, 401)
	finish(b, enroll, next, second, 0, 401)
	verify, opts = beginAdd()
	enroll, next = challenge(finish(b, verify, opts, first, 2, 200))
	finish(b, enroll, next, second, 0, 200)
	const login = `{"kind":"login","owner":"jerome"}`
	signIn := func(k testKey, n uint32) browser {
		t.Helper()
		f, o := startFlow(t, h, login)
		if len(o.PublicKey.AllowCredentials) != 2 {
			t.Fatal("missing passkeys")
		}
		return finishFlow(t, h, f, k.credential(t, o, origin, initial.PublicKey.User.ID, n))
	}
	another, backup := signIn(first, 3), signIn(second, 1)
	inspect := func(want int) []struct{ ID string } {
		t.Helper()
		w := checkResponse(t, h, b.request(manage, `{"kind":"list"}`), 200)
		var view struct{ Keys []struct{ ID string } }
		if json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Keys) != want || strings.Contains(w.Body.String(), encodeID(first.id)) {
			t.Fatal("invalid passkey list")
		}
		return view.Keys
	}
	keys := inspect(2)
	remove := fmt.Sprintf(`{"kind":"remove","target":%q}`, keys[1].ID)
	verify, opts = challenge(checkResponse(t, h, b.request(manage, remove), 200))
	if len(opts.PublicKey.AllowCredentials) != 1 || opts.PublicKey.AllowCredentials[0].ID != encodeID(first.id) {
		t.Fatal("must prove possession of a remaining credential")
	}
	finish(b, verify, opts, second, 2, 401)
	verify, opts = challenge(checkResponse(t, h, b.request(manage, remove), 200))
	finish(b, verify, opts, first, 4, 200)
	inspect(1)
	for _, stale := range []browser{another, backup} {
		checkResponse(t, h, stale.request(jeromePath, ""), 401)
	}
	verify, opts = beginAdd()
	enroll, next = challenge(finish(b, verify, opts, first, 5, 200))
	finish(b, enroll, next, second, 0, 200)
	backup = signIn(second, 1)
	recoverBody := strings.Replace(setupBody(initial.RecoveryCode), "setup", "recover", 1)
	f, o := startFlow(t, h, recoverBody)
	if len(o.PublicKey.ExcludeCredentials) != 2 {
		t.Fatal("recovery did not exclude every key")
	}
	finishFlow(t, h, f, newKey(t).credential(t, o, origin, "", 0))
	for _, stale := range []browser{b, backup} {
		checkResponse(t, h, stale.request(jeromePath, ""), 401)
	}
	for _, k := range []testKey{first, second} {
		f, o := startFlow(t, h, login)
		if len(o.PublicKey.AllowCredentials) != 1 {
			t.Fatal("obsolete passkeys after recovery")
		}
		checkResponse(t, h, f.request(finishPath, k.credential(t, o, origin, initial.PublicKey.User.ID, 6)), 401)
	}
}

func TestCustomOwnerIsolation(t *testing.T) {
	r, _ := testRegistry(t)
	const first = "jun-2"
	const second = "suri_3"
	const third = "aya"
	service, err := newProfileService(t.Context(), r, first, second, third)
	if err != nil {
		t.Fatal(err)
	}
	a, codes, err := newAccounts(service, authHost)
	if err != nil || len(codes) != 3 || codes["jerome"] != "" {
		t.Fatal("unexpected owner configuration")
	}
	h := handler{host: authHost, accounts: a, service: service}
	sender := ownerSession(t, h, first, codes[first])
	receiver := ownerSession(t, h, second, codes[second])
	outside := ownerSession(t, h, third, codes[third])
	const route = "/api/owners/"
	checkResponse(t, h, sender.request(route+first, ""), 200)
	checkResponse(t, h, outside.request(route+first, ""), 403)
	checkResponse(t, h, outside.request(route+second+"/approvals", ""), 403)
	checkResponse(t, h, receiver.request(route+second+"/approvals", ""), 200)
	client := approvedClient(t, h, first, "notes")
	approvedClient(t, h, second, "notes")
	approvedClient(t, h, third, "notes")
	link := startContact(t, h, first, client, "@"+second+"/notes", "one")
	view := viewAccount(t, h, receiver, route+second, "")
	if len(view.Clients) != 1 || view.Clients[0].Peer != "@"+first+"/notes" || view.Clients[0].Thread.ID != link {
		t.Fatal("custom owner contact missing or misdirected")
	}
	if got := viewAccount(t, h, outside, route+third, ""); len(got.Clients) != 0 {
		t.Fatal("unrelated owner saw another pair")
	}
}

func TestPasskeyManagementRejectsChangedSession(t *testing.T) {
	h, codes := accountHandler(t)
	first := newKey(t)
	f, initial := startFlow(t, h, setupBody(codes["jerome"]))
	owner := finishFlow(t, h, f, first.credential(t, initial, origin, "", 0))
	f, login := startFlow(t, h, `{"kind":"login","owner":"jerome"}`)
	other := finishFlow(t, h, f, first.credential(t, login, origin, initial.PublicKey.User.ID, 1))
	begin := checkResponse(t, h, owner.request("/api/auth/passkeys", `{"kind":"add"}`), 200)
	var opts options
	if err := json.Unmarshal(begin.Body.Bytes(), &opts); err != nil {
		t.Fatal(err)
	}
	req := other.request(finishPath, first.credential(t, opts, origin, initial.PublicKey.User.ID, 2))
	req.Header.Set("X-Owner-Flow", opts.FlowID)
	req.AddCookie(secureCookie(t, begin))
	checkResponse(t, h, req, 401)
	account, err := h.accounts.registry.Account(t.Context(), "jerome")
	if err != nil || account.Revision != 2 || len(account.Passkeys) != 1 {
		t.Fatal("changed session mutated the account")
	}
}
