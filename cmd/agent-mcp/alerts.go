//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"sync"

	"agent-messenger/internal/agentclient"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const countsURI = "agent-messenger://inbox/counts"

var errAlerts = errors.New("resource unavailable")

func validateURI(uri string) error {
	if uri != countsURI {
		return errAlerts
	}
	return nil
}

// Each stdio adapter serves exactly one connection. Multiple listen streams
// share a single wait, and legacy subscriptions replace the previous one.
type inboxAlerts struct {
	session  *agentclient.Session
	server   *mcp.Server
	lifetime context.Context

	mu          sync.Mutex
	legacy      bool
	subscribers int
	cancel      context.CancelFunc
}

func (a *inboxAlerts) read(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	counts, err := a.session.Counts(ctx)
	if err != nil {
		return nil, errAlerts
	}
	data, err := json.Marshal(counts)
	if err != nil {
		return nil, errAlerts
	}
	return &mcp.ReadResourceResult{
		Cacheable: mcp.Cacheable{CacheScope: "private", TTLMs: 0},
		Contents:  []*mcp.ResourceContents{{Text: string(data)}},
	}, nil
}

// The SDK records the subscription only after SubscribeHandler returns.
// Take the baseline before registration and start delivery after it. For
// subscriptions/listen the handler returns only on cancellation, so the
// SDK's acknowledgement is the point at which the stream becomes ready.
type registeredKey struct{}

func (a *inboxAlerts) send(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		if err == nil && method == "notifications/subscriptions/acknowledged" {
			if registered, ok := ctx.Value(registeredKey{}).(func()); ok {
				registered()
			}
		}
		return result, err
	}
}

func (a *inboxAlerts) receive(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		// Successful initialize always negotiates a legacy connection, even
		// if the requested version was newer. Per-request _meta can override
		// ProtocolVersion(), so it cannot identify the connection's mode.
		switch method {
		case "initialize", "server/discover":
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.legacy && method == "server/discover" {
				return nil, errAlerts
			}
			result, err := next(ctx, method, req)
			if err == nil && method == "initialize" {
				a.legacy = true
			}
			return result, err
		case "resources/subscribe", "resources/unsubscribe", "subscriptions/listen":
		default:
			return next(ctx, method, req)
		}
		a.mu.Lock()
		unlock := sync.OnceFunc(a.mu.Unlock)
		defer unlock()
		switch r := req.(type) {
		case *mcp.SubscribeRequest:
			if !a.legacy || r.Params.URI != countsURI {
				return nil, errAlerts
			}
		case *mcp.UnsubscribeRequest:
			if !a.legacy {
				return nil, errAlerts
			}
			result, err := next(ctx, method, req)
			if err == nil {
				a.stop()
			}
			return result, err
		case *mcp.SubscriptionsListenRequest:
			version, _ := r.Params.Meta[mcp.MetaKeyProtocolVersion].(string)
			if a.legacy || version != "2026-07-28" {
				return nil, errAlerts
			}
			if r.Params.Notifications == nil || len(r.Params.Notifications.ResourceSubscriptions) == 0 {
				unlock()
				return next(ctx, method, req)
			}
			uris := r.Params.Notifications.ResourceSubscriptions
			if len(uris) != 1 || uris[0] != countsURI {
				return nil, errAlerts
			}
		}

		var baseline agentclient.Signal
		if a.cancel == nil {
			var err error
			baseline, err = a.session.Wait(ctx, "")
			if err != nil {
				return nil, errAlerts
			}
		}
		if method == "resources/subscribe" {
			result, err := next(ctx, method, req)
			if err == nil {
				a.subscribers = 1
				a.start(baseline.Cursor)
			}
			return result, err
		}

		// The SDK calls the sending middleware synchronously on this
		// request. On failure before acknowledgement, defer unlock above.
		active := false
		registered := func() {
			a.subscribers++
			a.start(baseline.Cursor)
			active = true
			unlock()
		}
		result, err := next(context.WithValue(ctx, registeredKey{}, registered), method, req)
		if active {
			a.mu.Lock()
			a.stop()
			a.mu.Unlock()
		}
		return result, err
	}
}

func (a *inboxAlerts) start(cursor string) {
	if a.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.lifetime)
	a.cancel = cancel
	go a.watch(ctx, cursor)
}

func (a *inboxAlerts) stop() {
	if a.subscribers == 0 {
		return
	}
	a.subscribers--
	if a.subscribers == 0 && a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

func (a *inboxAlerts) watch(ctx context.Context, cursor string) {
	for {
		signal, err := a.session.Wait(ctx, cursor)
		if ctx.Err() != nil {
			return
		}
		if err == nil && signal.Cursor == cursor {
			continue
		}
		a.mu.Lock()
		if ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		// A failed wait invalidates cached state once. The host must read
		// explicitly to obtain fresh totals, even when the queue is empty.
		a.server.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: countsURI})
		if err != nil {
			a.cancel()
			a.cancel = nil
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
		cursor = signal.Cursor
	}
}
