// Package api exposes the local mailbox to two simulated clients.
package api

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agent-messenger/internal/mailbox"
)

// Principal binds a fixture credential to an agent and its allowed operations.
type Principal struct {
	Agent    string
	WaitOnly bool
}

// Timing configures the polling interval and deadline for wait requests.
// Nonpositive values use the defaults of 100 milliseconds and 5 seconds, respectively.
type Timing struct {
	Interval time.Duration
	Timeout  time.Duration
}

type handler struct {
	store  *mailbox.Store
	admit  Admit
	timing Timing
}

// NewAuthorized constructs the mailbox handler with per-request admission.
func NewAuthorized(store *mailbox.Store, admit Admit, timing Timing) http.Handler {
	h := &handler{store: store, admit: admit, timing: timing}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/messages", h.route(http.MethodPost, false, h.send))
	mux.HandleFunc("/v1/inbox", h.route(http.MethodGet, false, h.inbox))
	mux.HandleFunc("/v1/wait", h.route(http.MethodGet, true, h.notify))
	mux.HandleFunc("/v1/messages/{id}", h.route(http.MethodGet, false, h.read))
	mux.HandleFunc("/v1/messages/{id}/ack", h.route(http.MethodPost, false, h.ack))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Reject noncanonical paths before ServeMux can redirect them.
		if p := r.URL.EscapedPath(); p != path.Clean(p) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func paired(agent string) bool { return agent == "a" || agent == "b" }

var bearer = regexp.MustCompile(`^(?i:Bearer) +([A-Za-z0-9._~+/-]+=*)$`)

func (h *handler) route(method string, waitOnly bool, serve func(http.ResponseWriter, *http.Request, Grant)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var token string
		if values := r.Header.Values("Authorization"); len(values) == 1 {
			if match := bearer.FindStringSubmatch(values[0]); match != nil {
				token = match[1]
			}
		}
		grant, status := h.admit(r.Context(), token, waitOnly)
		if status == 0 {
			defer grant.Release()
		}
		// Invalid headers use the shared budget but can never authorize a request.
		if token == "" && status != http.StatusTooManyRequests {
			status = http.StatusUnauthorized
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if r.Method != method {
			w.Header().Set("Allow", method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		serve(w, r, grant)
	}
}

var requestKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// sendFields accepts exactly one object with three distinct string-valued fields.
func sendFields(data []byte) (map[string]string, bool) {
	if !jsontext.Value(data).IsValid() {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}
	fields := make(map[string]string, 3)
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || (key != "to" && key != "key" && key != "body") {
			return nil, false
		}
		if _, repeated := fields[key]; repeated {
			return nil, false
		}
		token, err = d.Token()
		value, ok := token.(string)
		if err != nil || !ok {
			return nil, false
		}
		fields[key] = value
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || len(fields) != 3 {
		return nil, false
	}
	_, err := d.Token()
	return fields, err == io.EOF
}

func (h *handler) send(w http.ResponseWriter, r *http.Request, grant Grant) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		var overflow *http.MaxBytesError
		if errors.As(err, &overflow) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	fields, ok := sendFields(data)
	to, key, body := fields["to"], fields["key"], fields["body"]
	if !ok || !paired(to) || to == grant.Agent || !requestKey.MatchString(key) || len(body) > 4096 || strings.TrimSpace(body) == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var id int64
	var created bool
	if !grant.check(w, func() {
		id, created, err = h.store.Send(grant.Context, grant.Agent, to, key, body)
	}) {
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]int64{"id": id})
}

type header struct {
	ID   int64  `json:"id"`
	From string `json:"from"`
}

func (h *handler) inbox(w http.ResponseWriter, r *http.Request, grant Grant) {
	var rows []mailbox.Header
	var err error
	if !grant.check(w, func() { rows, err = h.store.Pending(grant.Context, grant.Agent) }) {
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	items := make([]header, len(rows))
	for i, row := range rows {
		items[i] = header{ID: row.ID, From: row.From}
	}
	writeJSON(w, http.StatusOK, map[string][]header{"items": items})
}

func messageID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	n, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	if err != nil || n == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return 0, false
	}
	return int64(n), true
}

func (h *handler) read(w http.ResponseWriter, r *http.Request, grant Grant) {
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	var msg mailbox.Message
	var err error
	if !grant.check(w, func() { msg, err = h.store.Read(grant.Context, grant.Agent, id) }) {
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		header
		Body string `json:"body"`
	}{header{ID: msg.ID, From: msg.From}, msg.Body})
}

func (h *handler) ack(w http.ResponseWriter, r *http.Request, grant Grant) {
	id, ok := messageID(w, r)
	if !ok {
		return
	}
	var err error
	if !grant.check(w, func() { err = h.store.Ack(grant.Context, grant.Agent, id) }) {
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mailbox.ErrConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, mailbox.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
