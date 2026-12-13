package agentclient

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	errDenied      = errors.New("denied")
	errUnavailable = errors.New("unavailable")
)

type client struct {
	port  int
	local string
}

// RoundTrip makes exactly one request. The numeric destination bypasses
// DNS, while the server requires the literal localhost authority.
func (c client) post(ctx context.Context, route, key string, input, output any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(input)
	if err != nil || len(data) > 4096 {
		return errUnavailable
	}
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	port := strconv.Itoa(c.port)
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://127.0.0.1:"+port+"/api/client/"+route, bytes.NewReader(data))
	if err != nil {
		return errUnavailable
	}
	req.Host = "localhost:" + port
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Client", "1")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	transport := http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return errDenied
	}
	if resp.StatusCode != 200 || len(resp.Header.Values("Content-Type")) != 1 || resp.Header.Get("Content-Type") != "application/json" ||
		len(resp.Header.Values("Cache-Control")) != 1 || resp.Header.Get("Cache-Control") != "no-store" {
		return errUnavailable
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(body) > limit || json.Unmarshal(body, output, json.RejectUnknownMembers(true)) != nil {
		return errUnavailable
	}
	return nil
}

func (c client) verify(ctx context.Context, want identity, scope, key string) error {
	var got identity
	if err := c.post(ctx, "identity", key, map[string]string{"scope": scope}, &got); err != nil {
		return err
	}
	if got != want {
		return errDenied
	}
	return nil
}

type metadata struct {
	ThreadID string    `json:"threadId"`
	ID       string    `json:"id"`
	From     string    `json:"from"`
	At       time.Time `json:"at"`
	ReplyTo  *string   `json:"replyTo"`
	Origin   string    `json:"origin"`
	Kind     string    `json:"kind"`
}

func (c client) validPeer(peer string) bool {
	return peer != c.local && addressPattern.MatchString(peer)
}

func (c client) validMetadata(m metadata) bool {
	if !encoded(m.ThreadID, 16) || !encoded(m.ID, 16) || !c.validPeer(m.From) ||
		m.At.IsZero() || m.At.Location() != time.UTC || m.ReplyTo == nil {
		return false
	}
	owner, _, _ := strings.Cut(c.local, "/")
	sender, _, _ := strings.Cut(m.From, "/")
	origin := "trusted"
	if sender == owner {
		origin = "internal"
	}
	if m.Origin != origin {
		return false
	}
	if *m.ReplyTo == "" {
		return m.Kind == "request" || m.Kind == "note"
	}
	return m.Kind == "reply" && *m.ReplyTo != m.ID && encoded(*m.ReplyTo, 16)
}

func (m metadata) matches(view string) bool {
	switch view {
	case "", "all":
		return true
	case "internal", "trusted":
		return view == m.Origin
	case "requests":
		return m.Kind == "request"
	case "replies":
		return m.Kind == "reply"
	case "notes":
		return m.Kind == "note"
	}
	return false
}

func validText(s string) bool {
	return len(s) <= 512 && utf8.ValidString(s) && strings.TrimSpace(s) != ""
}

type link struct {
	ThreadID string `json:"threadId"`
	Peer     string `json:"peer"`
	State    string `json:"state"`
}

func (c client) validLink(l link) bool {
	return encoded(l.ThreadID, 16) && c.validPeer(l.Peer) && (l.State == "active" || l.State == "pending")
}

func (c client) start(ctx context.Context, key, peer, retry, body string) (any, error) {
	in := map[string]string{"peer": peer, "key": retry, "body": body}
	var out link
	if err := c.post(ctx, "start", key, in, &out); err != nil {
		return nil, err
	}
	if !c.validLink(out) || out.Peer != peer {
		return nil, errUnavailable
	}
	return out, nil
}

func (c client) threads(ctx context.Context, key string) (any, error) {
	var out struct {
		Items []link `json:"items"`
	}
	if err := c.post(ctx, "threads", key, struct{}{}, &out); err != nil {
		return nil, err
	}
	if out.Items == nil {
		return nil, errUnavailable
	}
	ids, peers := map[string]bool{}, map[string]bool{}
	for _, l := range out.Items {
		if !c.validLink(l) || ids[l.ThreadID] || peers[l.Peer] {
			return nil, errUnavailable
		}
		ids[l.ThreadID], peers[l.Peer] = true, true
	}
	return out, nil
}

type contactNotice struct {
	Kind     string `json:"kind"`
	ThreadID string `json:"threadId"`
	Peer     string `json:"peer"`
}

type inboxResult[T any] struct {
	Items     []T    `json:"items"`
	Next      string `json:"next,omitzero"`
	Remaining int    `json:"remaining"`
}

func (c client) inbox(ctx context.Context, key string, in map[string]string) (any, error) {
	view := in["view"]
	if view == "system" {
		// At most one live pair can exist with any given peer.
		peers := map[string]bool{}
		return fetchInbox(ctx, c, key, in, func(n contactNotice) (string, bool) {
			if n.Kind != "contact_approved" || !encoded(n.ThreadID, 16) || !c.validPeer(n.Peer) || peers[n.Peer] {
				return "", false
			}
			peers[n.Peer] = true
			return n.ThreadID, true
		})
	}
	return fetchInbox(ctx, c, key, in, func(m metadata) (string, bool) {
		return m.ID, c.validMetadata(m) && m.matches(view)
	})
}

// Decode each view into its own closed shape, with the same pagination rules.
func fetchInbox[T any](ctx context.Context, c client, key string, in map[string]string, cursor func(T) (string, bool)) (any, error) {
	const pageSize = 25
	var page struct {
		Items     []T            `json:"items"`
		Next      jsontext.Value `json:"next"` // Distinguish omission from explicit null.
		Remaining *int           `json:"remaining"`
	}
	if err := c.post(ctx, "inbox", key, in, &page); err != nil {
		return nil, err
	}
	n := len(page.Items)
	if page.Items == nil || n > pageSize || page.Remaining == nil || *page.Remaining < 0 || *page.Remaining > math.MaxInt-n {
		return nil, errUnavailable
	}
	seen := map[string]bool{in["after"]: true}
	var last string
	for _, item := range page.Items {
		id, valid := cursor(item)
		if !valid || seen[id] {
			return nil, errUnavailable
		}
		seen[id] = true
		last = id
	}
	out := inboxResult[T]{Items: page.Items, Remaining: *page.Remaining}
	if out.Remaining > 0 {
		if n != pageSize || json.Unmarshal(page.Next, &out.Next) != nil || out.Next != last {
			return nil, errUnavailable
		}
	} else if page.Next != nil {
		return nil, errUnavailable
	}
	return out, nil
}

type messageTarget struct {
	ThreadID string `json:"threadId"`
	ID       string `json:"id"`
}

func (c client) ack(ctx context.Context, key, thread, id string) (any, error) {
	in := messageTarget{ThreadID: thread, ID: id}
	var out messageTarget
	if err := c.post(ctx, "ack", key, in, &out); err != nil {
		return nil, err
	}
	if out != in {
		return nil, errUnavailable
	}
	return out, nil
}

func (c client) read(ctx context.Context, key, thread, id string) (any, error) {
	var out struct {
		metadata
		Body string `json:"body"`
	}
	if err := c.post(ctx, "read", key, messageTarget{ThreadID: thread, ID: id}, &out); err != nil {
		return nil, err
	}
	if !c.validMetadata(out.metadata) || out.ID != id || out.ThreadID != thread || !validText(out.Body) {
		return nil, errUnavailable
	}
	return out, nil
}

func (c client) send(ctx context.Context, key, thread, retry, text, replyTo string) (any, error) {
	in := map[string]string{"threadId": thread, "key": retry, "body": text}
	if replyTo != "" {
		in["replyTo"] = replyTo
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := c.post(ctx, "send", key, in, &out); err != nil {
		return nil, err
	}
	if !encoded(out.ID, 16) {
		return nil, errUnavailable
	}
	return out, nil
}
