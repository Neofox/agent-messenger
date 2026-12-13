package dashboard

import (
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"agent-messenger/internal/identity"
)

type handler struct {
	host     string
	assets   fs.FS
	service  *Service
	accounts *accounts
}

const policy = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; " +
	"script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'"

func responseHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	responseHeaders(w)
	if r.Host != h.host || h.accounts != nil && h.host != "localhost:"+h.accounts.port {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	p := r.URL.Path
	if h.accounts != nil && h.service.persistent && strings.HasPrefix(p, "/api/guest/") {
		if h.service.guestOrigin != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		h.guest(w, r)
		return
	}
	if h.accounts != nil && strings.HasPrefix(p, "/api/client/") {
		h.client(w, r)
		return
	}
	if h.accounts != nil && (len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("X-Agent-Client")) != 0) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	origins := r.Header.Values("Origin")
	originRequired := r.Method == "POST" || len(origins) != 0
	sameOrigin := len(origins) == 1 && origins[0] == "http://"+h.host
	if originRequired && !sameOrigin {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	// Permit a query on the app entry point only. Reject path aliases
	// rather than redirecting a mutation or rewriting an asset path.
	entryQuery := p == "/" && strings.HasPrefix(r.RequestURI, "/?")
	if !strings.HasPrefix(p, "/") || r.RequestURI != p && !entryQuery {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if strings.HasPrefix(p, "/api/") {
		h.api(w, r)
		return
	}
	name := strings.TrimPrefix(p, "/")
	assets := h.assets
	switch name {
	case "":
		name = "index.html"
	case "approvals", "approvals/page.js", "approvals/page.css":
		if h.accounts == nil || !h.service.persistent {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		assets = approvalAssets
		if name == "approvals" {
			name = "approvals/index.html"
		}
	}
	contentType := assetTypes[path.Ext(name)]
	if !fs.ValidPath(name) || strings.Contains(p, "/.") || contentType == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := fs.ReadFile(assets, name)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Write(data)
}

var assetTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".png": "image/png", ".svg": "image/svg+xml", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/x-icon", ".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf",
}

func (h handler) api(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/session":
		if requireMethod(w, r, "GET") {
			h.accounts.session(w, r)
		}
		return
	case "/api/auth/begin", "/api/auth/finish", "/api/auth/logout", "/api/auth/passkeys":
		if h.accounts == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if requireMethod(w, r, "POST") {
			h.accounts.auth(w, r)
		}
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/owners/")
	owner, suffix, hasSuffix := strings.Cut(rest, "/")
	if !ok || owner == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var run func() (any, error)
	switch {
	case !hasSuffix:
		if !requireMethod(w, r, "GET") {
			return
		}
		run = func() (any, error) { return h.service.snapshotLocked(r.Context(), owner) }
	case suffix == "actions":
		if !requireMethod(w, r, "POST") {
			return
		}
		action, status := readAction(w, r)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		run = func() (any, error) { return h.service.applyLocked(r.Context(), owner, action) }
	case suffix == "approvals" && h.accounts != nil:
		decision, status := readDecision(w, r)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		run = func() (any, error) { return h.service.approvalsLocked(r.Context(), owner, decision) }
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	snap, err := h.ownerOperation(r, owner, run)
	if err != nil {
		switch {
		case errors.Is(err, errSession):
			w.WriteHeader(http.StatusUnauthorized)
		case errors.Is(err, ErrUnknownOwner):
			w.WriteHeader(http.StatusNotFound)
		case errors.Is(err, ErrInvalidAction):
			w.WriteHeader(http.StatusBadRequest)
		case errors.Is(err, ErrStale):
			w.WriteHeader(http.StatusConflict)
		case errors.Is(err, identity.ErrDenied):
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, snap)
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	w.WriteHeader(http.StatusMethodNotAllowed)
	return false
}

var errSession = errors.New("session required")

func (h handler) ownerOperation(r *http.Request, owner string, run func() (any, error)) (any, error) {
	a := h.accounts
	if a != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
	}
	// Bind the session after waiting for any concurrent client operation.
	h.service.mu.Lock()
	defer h.service.mu.Unlock()
	if a != nil {
		s, err := a.boundSession(r)
		if errors.Is(err, identity.ErrDenied) {
			return nil, errSession
		}
		if err != nil {
			return nil, err
		}
		if owner != s.Handle {
			return nil, identity.ErrDenied
		}
	}
	if h.service.persistent != (a != nil) {
		return nil, identity.ErrDenied
	}
	return run()
}

func writeJSON(w http.ResponseWriter, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

// An optional field must be absent, never empty or null. This preserves the
// distinction needed by Action.valid when checking for unrelated fields.
var stringField = json.UnmarshalFunc(func(data []byte, dst *string) error {
	if json.Unmarshal(data, dst) != nil || *dst == "" {
		return ErrInvalidAction
	}
	return nil
})

var nonEmptyStrings = json.WithUnmarshalers(stringField)

// A supplied policy must be complete, even on an unrelated action. Reject
// null and {} rather than silently treating them as an omitted field.
var actionFields = json.WithUnmarshalers(json.JoinUnmarshalers(stringField, json.UnmarshalFunc(func(data []byte, dst *identity.AutomationLimits) error {
	if json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) != nil || !dst.Valid() {
		return ErrInvalidAction
	}
	return nil
}), json.UnmarshalFunc(func(data []byte, dst *identity.Retention) error {
	if json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) != nil || !dst.Valid() {
		return ErrInvalidAction
	}
	return nil
})))

func readJSON(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, int) {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	validParams := len(params) == 0 || len(params) == 1 && strings.EqualFold(params["charset"], "utf-8")
	if len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 ||
		err != nil || media != "application/json" || !validParams {
		return nil, http.StatusUnsupportedMediaType
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, http.StatusRequestEntityTooLarge
		}
		return nil, http.StatusBadRequest
	}
	return data, 0
}

func readAction(w http.ResponseWriter, r *http.Request) (Action, int) {
	data, status := readJSON(w, r, 4<<10)
	if status != 0 {
		return Action{}, status
	}
	// JSON v2 rejects duplicate keys, invalid UTF-8 and case variants.
	var action Action
	if json.Unmarshal(data, &action, json.RejectUnknownMembers(true), actionFields) != nil {
		return Action{}, http.StatusBadRequest
	}
	return action, 0
}
