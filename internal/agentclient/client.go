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

	"agent-messenger/internal/sharing"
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
	requestLimit := 4096
	if route == "share" || route == "group-share" {
		requestLimit = sharing.MaxWire
	}
	data, err := json.Marshal(input)
	if err != nil || len(data) > requestLimit {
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

// A missing marker is an ordinary message. Explicit null or empty markers
// are invalid and must not be mistaken for omission.
type attachment string

func (a *attachment) UnmarshalJSON(data []byte) error {
	var kind string
	if json.Unmarshal(data, &kind) != nil || kind != "file" && kind != "folder" && kind != "removed" {
		return errUnavailable
	}
	*a = attachment(kind)
	return nil
}

func (a attachment) validBody(body string) bool {
	switch a {
	case "":
		return validText(body)
	case "file":
		return body == "Shared a file."
	case "folder":
		return body == "Shared a folder."
	case "removed":
		return body == "Shared a file." || body == "Shared a folder."
	}
	return false
}

type messageMetadata struct {
	ThreadID   string     `json:"threadId"`
	ID         string     `json:"id"`
	At         time.Time  `json:"at"`
	ReplyTo    *string    `json:"replyTo"`
	Kind       string     `json:"kind"`
	Attachment attachment `json:"attachment,omitempty"`
}

func (m messageMetadata) valid() bool {
	if !encoded(m.ThreadID, 16) || !encoded(m.ID, 16) || m.At.IsZero() || m.At.Location() != time.UTC || m.ReplyTo == nil {
		return false
	}
	if m.Attachment != "" {
		return m.Kind == "note" && *m.ReplyTo == ""
	}
	if *m.ReplyTo == "" {
		return m.Kind == "request" || m.Kind == "note"
	}
	return m.Kind == "reply" && *m.ReplyTo != m.ID && encoded(*m.ReplyTo, 16)
}

type metadata struct {
	messageMetadata
	From   string `json:"from"`
	Origin string `json:"origin"`
}

func (c client) validPeer(peer string) bool {
	return peer != c.local && addressPattern.MatchString(peer)
}

func (c client) validMetadata(m metadata) bool {
	if !m.messageMetadata.valid() || !c.validPeer(m.From) {
		return false
	}
	owner, _, _ := strings.Cut(c.local, "/")
	sender, _, _ := strings.Cut(m.From, "/")
	origin := "trusted"
	if sender == owner {
		origin = "internal"
	}
	return m.Origin == origin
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

type messagePage[T any] struct {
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

func fetchInbox[T any](ctx context.Context, c client, key string, in map[string]string, cursor func(T) (string, bool)) (any, error) {
	var page pageResponse[T]
	if err := c.post(ctx, "inbox", key, in, &page); err != nil {
		return nil, err
	}
	return page.validate(in["after"], math.MaxInt, cursor)
}

// Decode each operation into its own closed item shape and share the pagination rules.
type pageResponse[T any] struct {
	Items     []T            `json:"items"`
	Next      jsontext.Value `json:"next"` // Distinguish omission from explicit null.
	Remaining *int           `json:"remaining"`
}

func (page pageResponse[T]) validate(anchor string, maximum int, cursor func(T) (string, bool)) (any, error) {
	const pageSize = 25
	n := len(page.Items)
	if page.Items == nil || n > pageSize || page.Remaining == nil || *page.Remaining < 0 || *page.Remaining > maximum-n {
		return nil, errUnavailable
	}
	seen := map[string]bool{anchor: true}
	var last string
	for _, item := range page.Items {
		id, valid := cursor(item)
		if !valid || seen[id] {
			return nil, errUnavailable
		}
		seen[id] = true
		last = id
	}
	out := messagePage[T]{Items: page.Items, Remaining: *page.Remaining}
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
	return c.confirm(ctx, "ack", key, thread, id)
}

func (c client) confirm(ctx context.Context, route, key, thread, id string) (any, error) {
	in := messageTarget{ThreadID: thread, ID: id}
	var out messageTarget
	if err := c.post(ctx, route, key, in, &out); err != nil {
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
	if !c.validMetadata(out.metadata) || out.ID != id || out.ThreadID != thread || !out.Attachment.validBody(out.Body) {
		return nil, errUnavailable
	}
	return out, nil
}

func (c client) send(ctx context.Context, key, thread, retry, text, replyTo string) (any, error) {
	in := map[string]string{"threadId": thread, "key": retry, "body": text}
	if replyTo != "" {
		in["replyTo"] = replyTo
	}
	return c.appendMessage(ctx, "send", key, in)
}

func (c client) appendMessage(ctx context.Context, route, key string, in any) (any, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := c.post(ctx, route, key, in, &out); err != nil {
		return nil, err
	}
	if !encoded(out.ID, 16) {
		return nil, errUnavailable
	}
	return out, nil
}
