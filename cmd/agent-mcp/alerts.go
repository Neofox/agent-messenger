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
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{Text: string(data)}}}, nil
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
		switch r := req.(type) {
		case *mcp.SubscribeRequest:
			if r.ProtocolVersion() >= "2026-07-28" || r.Params.URI != countsURI {
				return nil, errAlerts
			}
		case *mcp.UnsubscribeRequest:
			if r.ProtocolVersion() >= "2026-07-28" {
				return nil, errAlerts
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			result, err := next(ctx, method, req)
			if err == nil {
				a.stop()
			}
			return result, err
		case *mcp.SubscriptionsListenRequest:
			if r.Params.Notifications == nil || len(r.Params.Notifications.ResourceSubscriptions) == 0 {
				return next(ctx, method, req)
			}
			uris := r.Params.Notifications.ResourceSubscriptions
			if r.Params.Meta[mcp.MetaKeyProtocolVersion] == nil || len(uris) != 1 || uris[0] != countsURI {
				return nil, errAlerts
			}
		default:
			return next(ctx, method, req)
		}

		a.mu.Lock()
		unlock := sync.OnceFunc(a.mu.Unlock)
		defer unlock()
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
