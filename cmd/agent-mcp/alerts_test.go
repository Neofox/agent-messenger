//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testURI = "agent-messenger://inbox/counts"
const resourceParams = `{"uri":"` + testURI + `"}`
const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"fixture","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}`
const listenParams = `{` + modernMeta + `,"notifications":{"resourceSubscriptions":["` + testURI + `"]}}`

func alertFixture(t *testing.T, handle func(http.ResponseWriter, *http.Request, string)) []string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" {
			t.Error("invalid request")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/api/client/identity" {
			io.WriteString(w, `{"id":"`+publicID+`","address":"`+address+`"}`)
			return
		}
		handle(w, r, string(body))
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	return append(fixture(t, port), "-port", strconv.Itoa(port))
}

func launchAlerts(t *testing.T, args []string) *host {
	t.Helper()
	return launchLegacyAlerts(t, args, "2025-11-25")
}

func launchLegacyAlerts(t *testing.T, args []string, requested string) *host {
	t.Helper()
	h := launchHost(t, append(args, "-alerts"))
	var init struct {
		ProtocolVersion string
		Capabilities    struct {
			Resources struct{ Subscribe, ListChanged bool }
		}
	}
	h.request("initialize", fmt.Sprintf(`{"protocolVersion":%q,"clientInfo":{"name":"fixture","version":"1"},"capabilities":{}}`, requested), &init)
	if init.ProtocolVersion != "2025-11-25" || !init.Capabilities.Resources.Subscribe || init.Capabilities.Resources.ListChanged {
		t.Fatal("expected subscribable resources with a fixed list")
	}
	h.write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return h
}

func TestAlertsLegacyMode(t *testing.T) {
	var calls atomic.Int32
	args := alertFixture(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		calls.Add(1)
		w.WriteHeader(403)
	})
	h := launchAlerts(t, args)
	for _, v := range []string{`"2025-11-25"`, `true`, `""`, `"2026-07-28"`} {
		h.request("subscriptions/listen", strings.Replace(listenParams, `"2026-07-28"`, v, 1), nil)
	}
	if calls.Load() != 0 {
		t.Error("listen bypassed the legacy connection mode")
	}
	h.request("server/discover", "{"+modernMeta+"}", nil)
}

func TestAlertsDiscoveryAndRead(t *testing.T) {
	var requests atomic.Int32
	args := alertFixture(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/client/counts" || body != "{}" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
			t.Error("expected counts under the read grant")
			return
		}
		if requests.Add(1) > 2 {
			w.WriteHeader(403)
			io.WriteString(w, marker)
			return
		}
		io.WriteString(w, `{"direct":23,"group":5}`)
	})
	disabled := connect(t, args, "2025-11-25")
	disabled.request("resources/read", resourceParams, nil)
	disabled.request("resources/subscribe", resourceParams, nil)
	h := launchAlerts(t, args)
	var list struct {
		Resources []struct{ URI, MIMEType string }
	}
	h.request("resources/list", "{}", &list)
	if len(list.Resources) != 1 || list.Resources[0].URI != testURI || list.Resources[0].MIMEType != "application/json" {
		t.Fatal("expected only the counts resource")
	}
	h.request("tools/list", "{}", &struct{}{})
	for _, method := range []string{"resources/read", "resources/subscribe", "resources/unsubscribe"} {
		h.request(method, `{"uri":"agent-messenger://inbox/counts?PRIVATE_CANARY"}`, nil)
	}
	if requests.Load() != 0 {
		t.Fatal("unexpected dashboard request before explicit access")
	}
	var read struct {
		CacheScope string
		TTLMs      *int
		Contents   []struct{ URI, MIMEType, Text string }
	}
	h.request("resources/read", resourceParams, &read)
	if read.CacheScope != "private" || read.TTLMs == nil || *read.TTLMs != 0 {
		t.Fatal("counts must be private and immediately stale")
	}
	if len(read.Contents) != 1 || read.Contents[0].URI != testURI || read.Contents[0].MIMEType != "application/json" || read.Contents[0].Text != `{"direct":23,"group":5}` {
		t.Fatal("expected only counts as JSON text")
	}
	var tool struct{ StructuredContent map[string]int }
	disabled.request("tools/call", `{"name":"counts","arguments":{}}`, &tool)
	if !reflect.DeepEqual(tool.StructuredContent, map[string]int{"direct": 23, "group": 5}) {
		t.Fatal("expected counts independent of alert opt-in")
	}
	h.request("resources/read", resourceParams, nil)
	if requests.Load() != 3 {
		t.Fatal("expected a fresh query on every explicit read")
	}
}

func TestAlertsSessionStartRefused(t *testing.T) {
	cmd := adapter(t, append([]string{"session-start", "-alerts"}, fixture(t, 7373)...), passphrase)
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop"}`)
	checkHook(t, cmd, unknownInbox+"\n")
}

func expectUpdate(h *host, subscription int) {
	h.t.Helper()
	params := map[string]any{"uri": testURI}
	if subscription != 0 {
		params["_meta"] = map[string]any{"io.modelcontextprotocol/subscriptionId": float64(subscription)}
	}
	want := map[string]any{"jsonrpc": "2.0", "method": "notifications/resources/updated", "params": params}
	var got map[string]any
	if !h.out.Scan() || json.Unmarshal(h.out.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
		h.t.Fatal("expected a URI-only resource update")
	}
}

func TestAlertsLegacySubscription(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"revoked", 403}, {"offline", 503}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			cursor := strings.Repeat("D", 42) + "A"
			changed := strings.Repeat("F", 42) + "A"
			args := alertFixture(t, func(w http.ResponseWriter, r *http.Request, body string) {
				if r.URL.Path != "/api/client/wait" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("C", 42)+"A" {
					t.Error("expected only listen waits")
					return
				}
				n := calls.Add(1)
				switch n {
				case 1:
					if body != "{}" {
						t.Error("missing baseline")
					}
				case 2, 3:
					if body != `{"cursor":"`+cursor+`"}` {
						t.Error("lost baseline cursor")
					}
					if n == 3 {
						cursor = changed
					}
				case 4:
					if body != `{"cursor":"`+changed+`"}` {
						t.Error("did not advance cursor")
					}
					w.WriteHeader(tc.status)
					io.WriteString(w, marker)
					return
				default:
					t.Error("wait after failed signal")
					return
				}
				fmt.Fprintf(w, `{"pending":true,"cursor":%q}`, cursor)
			})
			h := launchAlerts(t, args)
			h.request("resources/subscribe", resourceParams, &struct{}{})
			expectUpdate(h, 0)
			expectUpdate(h, 0)
			h.request("ping", "{}", &struct{}{})
			if calls.Load() != 4 {
				t.Fatal("expected unchanged timeout, one change and final invalidation")
			}
		})
	}
}

func TestAlertsCancel(t *testing.T) {
	for _, how := range []string{"unsubscribe", "disconnect", "fallback"} {
		t.Run(how, func(t *testing.T) {
			started, cancelled := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			args := alertFixture(t, func(w http.ResponseWriter, r *http.Request, body string) {
				if r.URL.Path != "/api/client/wait" {
					t.Error("unexpected read")
					return
				}
				switch calls.Add(1) {
				case 1:
					fmt.Fprintf(w, `{"pending":false,"cursor":%q}`, strings.Repeat("A", 43))
				case 2:
					close(started)
					<-r.Context().Done()
					close(cancelled)
				default:
					t.Error("duplicate poller")
				}
			})
			version := "2025-11-25"
			if how == "fallback" {
				version = "2026-07-28"
			}
			h := launchLegacyAlerts(t, args, version)
			h.request("resources/subscribe", resourceParams, &struct{}{})
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("missing wait")
			}
			h.request("resources/subscribe", resourceParams, &struct{}{})
			if how == "disconnect" {
				h.in.Close()
			} else {
				h.request("resources/unsubscribe", resourceParams, &struct{}{})
			}
			select {
			case <-cancelled:
			case <-time.After(2 * time.Second):
				t.Fatal("wait was not cancelled")
			}
		})
	}
}

func TestAlertsModernStreams(t *testing.T) {
	update, waiting, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	args := alertFixture(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/client/wait" {
			t.Error("unexpected read")
			return
		}
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(403)
		case 2:
			if body != "{}" {
				t.Error("missing baseline")
			}
			fmt.Fprintf(w, `{"pending":false,"cursor":%q}`, strings.Repeat("A", 43))
		case 3:
			select {
			case <-update:
				fmt.Fprintf(w, `{"pending":true,"cursor":%q}`, strings.Repeat("D", 42)+"A")
			case <-r.Context().Done():
				t.Error("cancelled wait with a listener remaining")
			}
		case 4:
			close(waiting)
			<-r.Context().Done()
			close(cancelled)
		default:
			t.Error("unexpected additional poller")
		}
	})
	h := launchHost(t, append(args, "-alerts"))
	h.request("server/discover", "{"+modernMeta+"}", &struct{}{})
	h.request("subscriptions/listen", strings.Replace(listenParams, testURI, marker, 1), nil)
	if calls.Load() != 0 {
		t.Fatal("discovery or invalid subscription started a watch")
	}
	h.request("subscriptions/listen", listenParams, nil)
	if calls.Load() != 1 {
		t.Fatal("expected denied baseline")
	}
	for _, id := range []int{4, 5} {
		h.write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"subscriptions/listen","params":%s}`, id, listenParams))
		var ack struct {
			Method string
			Params struct {
				Meta map[string]int `json:"_meta"`
			}
		}
		if !h.out.Scan() || json.Unmarshal(h.out.Bytes(), &ack) != nil || ack.Method != "notifications/subscriptions/acknowledged" || ack.Params.Meta["io.modelcontextprotocol/subscriptionId"] != id {
			t.Fatal("missing subscription acknowledgement")
		}
	}
	// A legacy request must not replace or remove the SDK's active
	// streams, even if the request claims an older protocol version.
	h.id = 5
	h.request("initialize", `{"protocolVersion":"2025-11-25","clientInfo":{"name":"fixture","version":"1"},"capabilities":{}}`, nil)
	for _, params := range []string{resourceParams, `{"uri":"` + testURI + `","_meta":{"io.modelcontextprotocol/protocolVersion":"2025-11-25"}}`} {
		h.request("resources/unsubscribe", params, nil)
		h.request("resources/subscribe", params, nil)
	}
	for _, v := range []string{`"2025-11-25"`, `true`, `""`} {
		h.request("subscriptions/listen", strings.Replace(listenParams, `"2026-07-28"`, v, 1), nil)
	}
	cancel := func(id int) {
		t.Helper()
		h.write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`, id))
	}
	// Cancellation is a notification and the SDK drops the cancelled
	// stream's response. Round trip another request before changing state.
	cancel(4)
	h.request("server/discover", "{"+modernMeta+"}", &struct{}{})
	close(update)
	expectUpdate(h, 5)
	select {
	case <-waiting:
	case <-time.After(2 * time.Second):
		t.Fatal("remaining listener stopped polling")
	}
	cancel(5)
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("wait still active after final cancellation")
	}
}
