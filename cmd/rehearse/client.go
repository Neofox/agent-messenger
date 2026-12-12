package main

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"strings"

	"agent-messenger/internal/pilot"
)

type client struct {
	*trial
	pilot.Credentials
}

type response struct {
	code int
	body jsontext.Value
}

const (
	messages = "/v1/messages"
	inbox    = "/v1/inbox"
	wait     = "/v1/wait"
	empty    = `{"items":[]}`
	wake     = `{"pending":true}`
)

func (c client) request(ctx context.Context, method, path, payload string) response {
	// Each service generation has its own trusted certificate and address.
	transport, base := c.server.Client()
	if transport == nil {
		return response{}
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(payload))
	if err != nil {
		return response{}
	}
	token := c.Mailbox
	if path == wait {
		token = c.Wait
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := transport.Do(req)
	if err != nil {
		return response{}
	}
	defer res.Body.Close()
	const limit = 16 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || res.Header.Get("Cache-Control") != "no-store" {
		return response{}
	}
	if len(body) != 0 && res.Header.Get("Content-Type") != "application/json" {
		return response{}
	}
	return response{res.StatusCode, body}
}

func (c client) get(ctx context.Context, path string) response {
	return c.request(ctx, http.MethodGet, path, "")
}

// Compare complete responses privately, ignoring JSON whitespace and key order.
func (t *trial) expect(label string, got response, status int, want string) bool {
	expected := jsontext.Value(want)
	if want != "" {
		order := jsontext.ReorderRawObjects(true)
		if got.body.Format(order) != nil || expected.Format(order) != nil {
			return t.record(label, got.code, false)
		}
	}
	return t.record(label, got.code, got.code == status && string(got.body) == string(expected))
}

type message struct {
	from, to, key, body string
	id                  int64
}

func (m message) path() string { return fmt.Sprintf("%s/%d", messages, m.id) }

func (m message) payload() string {
	return fmt.Sprintf(`{"to":%q,"key":%q,"body":%q}`, m.to, m.key, m.body)
}

func (m message) receipt() string { return fmt.Sprintf(`{"id":%d}`, m.id) }

func (c client) send(ctx context.Context, label string, m *message) bool {
	got := c.request(ctx, http.MethodPost, messages, m.payload())
	var sent struct{ ID int64 }
	if json.Unmarshal(got.body, &sent) != nil || sent.ID <= 0 {
		return c.record(label, got.code, false)
	}
	m.id = sent.ID
	return c.expect(label, got, 201, m.receipt())
}

func (c client) pending(ctx context.Context, label string, m message) bool {
	want := fmt.Sprintf(`{"items":[{"id":%d,"from":%q}]}`, m.id, m.from)
	return c.expect(label, c.get(ctx, inbox), 200, want)
}

func (c client) fetch(ctx context.Context, label string, m message) bool {
	want := fmt.Sprintf(`{"id":%d,"from":%q,"body":%q}`, m.id, m.from, m.body)
	return c.expect(label, c.get(ctx, m.path()), 200, want)
}

func (c client) ack(ctx context.Context, label string, m message) bool {
	return c.expect(label, c.request(ctx, http.MethodPost, m.path()+"/ack", ""), 204, "")
}
