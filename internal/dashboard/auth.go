package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"agent-messenger/internal/identity"
)

type accounts struct {
	// Also held from session resolution through each dashboard operation.
	// Never held while reading a request body or writing a response.
	mu           sync.Mutex
	registry     *identity.Registry
	verifier     *webauthn.WebAuthn
	port         string
	now          func() time.Time
	setup        map[string][sha256.Size]byte
	setupExpires time.Time
	flows        map[[sha256.Size]byte]*ceremony
}

func newSecret() (string, [sha256.Size]byte) {
	var raw [32]byte
	rand.Read(raw[:])
	value := base64.RawURLEncoding.EncodeToString(raw[:])
	return value, sha256.Sum256([]byte(value))
}

func newAccounts(service *Service, host string) (*accounts, map[string]string, error) {
	port, ok := strings.CutPrefix(host, "localhost:")
	n, err := strconv.Atoi(port)
	if !ok || err != nil || n < 1 || n == 80 || n > 65535 || strconv.Itoa(n) != port {
		return nil, nil, identity.ErrDenied
	}
	verifier, err := newVerifier(host)
	if err != nil {
		return nil, nil, err
	}
	a := &accounts{
		registry: service.registry, verifier: verifier, port: port, now: time.Now,
		setup:        make(map[string][sha256.Size]byte),
		setupExpires: time.Now().Add(15 * time.Minute),
		flows:        make(map[[sha256.Size]byte]*ceremony),
	}
	codes := make(map[string]string)
	for owner := range service.tokens {
		account, err := a.registry.Account(context.Background(), owner)
		if err != nil {
			return nil, nil, err
		}
		if account.Revision == 0 {
			codes[owner], a.setup[owner] = newSecret()
		}
	}
	return a, codes, nil
}

func (a *accounts) setCookie(w http.ResponseWriter, kind, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "__Host-" + kind + "-" + a.port, Value: value,
		Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (a *accounts) cookie(r *http.Request, kind string) string {
	cookies := r.CookiesNamed("__Host-" + kind + "-" + a.port)
	if len(cookies) != 1 {
		return ""
	}
	return cookies[0].Value
}

type beginRequest struct {
	Kind  string `json:"kind"`
	Owner string `json:"owner"`
	Code  string `json:"code"`
}

func authStatus(err error) int {
	if errors.Is(err, identity.ErrDenied) {
		return http.StatusUnauthorized
	}
	return http.StatusInternalServerError
}

func (a *accounts) begin(ctx context.Context, req beginRequest) (challenge, string, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if !now.Before(a.setupExpires) {
		clear(a.setup)
	}
	f := &ceremony{expires: now.Add(ceremonyLifetime)}
	var account identity.Account
	var err error
	switch req.Kind {
	case "setup":
		want, ok := a.setup[req.Owner]
		got := sha256.Sum256([]byte(req.Code))
		if !ok || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
			return challenge{}, "", http.StatusUnauthorized
		}
		if a.setupExpires.Before(f.expires) {
			f.expires = a.setupExpires
		}
		account, err = a.registry.Account(ctx, req.Owner)
	case "recover":
		account, err = a.registry.CheckRecovery(ctx, req.Owner, req.Code)
	case "login":
		if req.Code != "" {
			return challenge{}, "", http.StatusBadRequest
		}
		account, err = a.registry.Account(ctx, req.Owner)
	default:
		return challenge{}, "", http.StatusBadRequest
	}
	if err != nil {
		return challenge{}, "", authStatus(err)
	}
	if (req.Kind == "setup") != (account.Revision == 0) {
		return challenge{}, "", http.StatusUnauthorized
	}
	return a.issue(f, account, req.Kind)
}

// Caller holds mu. Setup, recovery, login and management share a single
// bounded pool of expiring, one-use challenges.
func (a *accounts) issue(f *ceremony, account identity.Account, kind string) (challenge, string, int) {
	now := a.now()
	for id, pending := range a.flows {
		if !now.Before(pending.expires) {
			delete(a.flows, id)
		}
	}
	if len(a.flows) >= 128 {
		return challenge{}, "", http.StatusTooManyRequests
	}
	timeout := int(f.expires.Sub(a.now()).Milliseconds())
	if timeout <= 0 {
		return challenge{}, "", http.StatusUnauthorized
	}
	options, err := f.start(a.verifier, account, kind, timeout)
	if err != nil {
		return challenge{}, "", authStatus(err)
	}
	f.flowID = rand.Text()
	options.FlowID = f.flowID
	secret, key := newSecret()
	a.flows[key] = f
	return options, secret, 0
}

func (a *accounts) take(flowID, secret string) *ceremony {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := sha256.Sum256([]byte(secret))
	f := a.flows[key]
	if f == nil || f.flowID != flowID {
		return nil
	}
	delete(a.flows, key)
	if !a.now().Before(f.expires) {
		return nil
	}
	return f
}

func (a *accounts) commit(ctx context.Context, f *ceremony) (identity.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Recheck after verification and waiting for any dashboard operation.
	// For setup, expires is capped at the original setup grant's deadline.
	if !a.now().Before(f.expires) {
		return identity.Session{}, identity.ErrDenied
	}
	s, err := a.registry.CommitPasskey(ctx, f.update)
	if err == nil {
		delete(a.setup, s.Handle)
	}
	return s, err
}

func (a *accounts) resolve(r *http.Request) (identity.Session, error) {
	token := a.cookie(r, "session")
	if token == "" {
		return identity.Session{}, identity.ErrDenied
	}
	return a.registry.ResolveSession(r.Context(), token)
}

// Caller holds mu through the operation authorized by this binding.
func (a *accounts) boundSession(r *http.Request) (identity.Session, error) {
	s, err := a.resolve(r)
	if err != nil {
		return identity.Session{}, err
	}
	ids := r.Header.Values("X-Owner-Session")
	if len(ids) != 1 || ids[0] != s.ID {
		return identity.Session{}, identity.ErrDenied
	}
	return s, nil
}

func (a *accounts) logout(r *http.Request) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.boundSession(r); err != nil {
		return authStatus(err)
	}
	if err := a.registry.EndSession(r.Context(), a.cookie(r, "session")); err != nil {
		return authStatus(err)
	}
	return 0
}

func writeSession(w http.ResponseWriter, s identity.Session) {
	writeJSON(w, map[string]string{"mode": "accounts", "owner": s.Handle, "sessionId": s.ID})
}

func (a *accounts) signedOut(w http.ResponseWriter) {
	// Check that this browser returns Secure cookies on localhost before
	// offering enrollment. This public marker grants no authority.
	a.setCookie(w, "check", "1", 0)
	writeSession(w, identity.Session{})
}

func (a *accounts) session(w http.ResponseWriter, r *http.Request) {
	if a == nil {
		writeJSON(w, map[string]string{"mode": "demo"})
		return
	}
	a.mu.Lock()
	s, err := a.resolve(r)
	a.mu.Unlock()
	if errors.Is(err, identity.ErrDenied) {
		a.signedOut(w)
	} else if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	} else {
		writeSession(w, s)
	}
}

func (a *accounts) auth(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/auth/passkeys":
		data, status := readJSON(w, r, 4<<10)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		var req manageRequest
		if json.Unmarshal(data, &req, json.RejectUnknownMembers(true), nonEmptyStrings) != nil || (req.Kind == "remove") != (req.Target != "") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		a.manage(r, req, nil).write(a, w)
	case "/api/auth/begin":
		if a.cookie(r, "check") != "1" {
			w.WriteHeader(http.StatusPreconditionRequired)
			return
		}
		data, status := readJSON(w, r, 4<<10)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		var req beginRequest
		if json.Unmarshal(data, &req, json.RejectUnknownMembers(true), nonEmptyStrings) != nil || req.Owner == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		options, secret, status := a.begin(r.Context(), req)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		a.setCookie(w, "flow-"+options.FlowID, secret, int(ceremonyLifetime.Seconds()))
		writeJSON(w, options)
	case "/api/auth/finish":
		// Tabs share the jar. Only consume the attempt named by this tab.
		ids := r.Header.Values("X-Owner-Flow")
		if len(ids) != 1 || ids[0] == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		kind := "flow-" + ids[0]
		f := a.take(ids[0], a.cookie(r, kind))
		if f == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		a.setCookie(w, kind, "", -1)
		data, status := readJSON(w, r, 64<<10)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if err := f.verify(a.verifier, data); err != nil {
			w.WriteHeader(authStatus(err))
			return
		}
		if f.boundID != "" {
			a.manage(r, manageRequest{}, f).write(a, w)
			return
		}
		s, err := a.commit(r.Context(), f)
		if err != nil {
			w.WriteHeader(authStatus(err))
			return
		}
		a.setCookie(w, "session", s.Token, int((12 * time.Hour).Seconds()))
		writeSession(w, s)
	case "/api/auth/logout":
		data, status := readJSON(w, r, 4<<10)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		var empty *struct{}
		if json.Unmarshal(data, &empty, json.RejectUnknownMembers(true)) != nil || empty == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if status := a.logout(r); status != 0 {
			w.WriteHeader(status)
			return
		}
		a.setCookie(w, "session", "", -1)
		a.signedOut(w)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}
