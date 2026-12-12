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
	host    string
	assets  fs.FS
	service *Service
}

const policy = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; " +
	"script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'"

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")

	origins := r.Header.Values("Origin")
	originRequired := r.Method == "POST" || len(origins) != 0
	sameOrigin := len(origins) == 1 && origins[0] == "http://"+h.host
	if r.Host != h.host || originRequired && !sameOrigin {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	p := r.URL.Path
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
	if name == "" {
		name = "index.html"
	}
	contentType := assetTypes[path.Ext(name)]
	if !fs.ValidPath(name) || strings.Contains(p, "/.") || contentType == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := fs.ReadFile(h.assets, name)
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
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/owners/")
	owner, suffix, hasSuffix := strings.Cut(rest, "/")
	if !ok || owner == "" || hasSuffix && suffix != "actions" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	method := "GET"
	if hasSuffix {
		method = "POST"
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var snap Snapshot
	var err error
	if method == "GET" {
		snap, err = h.service.Snapshot(r.Context(), owner)
	} else {
		action, status := readAction(w, r)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		snap, err = h.service.Apply(r.Context(), owner, action)
	}
	if err != nil {
		switch {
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
	data, err := json.Marshal(snap)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

// An optional field must be absent, never empty or null. This preserves the
// distinction needed by Action.valid when checking for unrelated fields.
var nonEmptyStrings = json.WithUnmarshalers(json.UnmarshalFunc(func(data []byte, dst *string) error {
	if json.Unmarshal(data, dst) != nil || *dst == "" {
		return ErrInvalidAction
	}
	return nil
}))

func readAction(w http.ResponseWriter, r *http.Request) (Action, int) {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	validParams := len(params) == 0 || len(params) == 1 && strings.EqualFold(params["charset"], "utf-8")
	if len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 ||
		err != nil || media != "application/json" || !validParams {
		return Action{}, http.StatusUnsupportedMediaType
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return Action{}, http.StatusRequestEntityTooLarge
		}
		return Action{}, http.StatusBadRequest
	}
	// JSON v2 rejects duplicate keys, invalid UTF-8 and case variants.
	var action Action
	if json.Unmarshal(data, &action, json.RejectUnknownMembers(true), nonEmptyStrings) != nil {
		return Action{}, http.StatusBadRequest
	}
	return action, 0
}
