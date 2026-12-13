//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const (
	firstCursor = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	nextCursor  = "-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

func TestCountsRejectsInvalidSummary(t *testing.T) {
	for _, body := range []string{
		`{}`, `null`, `{"direct":0}`, `{"group":12}`,
		`{"direct":null,"group":0}`, `{"direct":0,"group":null}`,
		`{"direct":1,"group":-1}`, `{"direct":-1,"group":0}`,
		`{"direct":-0,"group":0}`, `{"direct":1.0,"group":0}`, `{"direct":0,"group":1e0}`,
		`{"direct":"0","group":0}`, `{"direct":0,"group":1.5}`,
		`{"direct":0,"group":9223372036854775808}`,
		`{"direct":0,"group":0,"direct":1}`, `{"direct":0,"group":1,"body":"private"}`,
	} {
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			if r.URL.Path == "/api/client/identity" {
				json.MarshalWrite(w, p.identity)
				return
			}
			io.WriteString(w, body)
		})
		if got, err := s.Call(t.Context(), "counts", nil); got != nil || err != errUnavailable {
			t.Errorf("accepted invalid counts %s or returned an uncontrolled error %v", body, err)
		}
	}
}

func TestWatchUsesIndependentGrantsAndReleasesLock(t *testing.T) {
	const (
		initial = `{"pending":true,"cursor":"` + firstCursor + `"}`
		changed = `{"pending":true,"cursor":"` + nextCursor + `"}`
		totals  = `{"direct":0,"group":16}`
		after   = `{"cursor":"` + firstCursor + `"}`
	)
	// The first count catches a transient 17th post, acknowledged before
	// the next wait. Reconcile even when the pending set returns to its
	// previous state. A later replacement should emit even at equal totals.
	steps := []alertStep{
		{"listen", "wait", "{}", initial},
		{"read", "counts", "{}", `{"direct":0,"group":17}`},
		{"listen", "wait", after, initial},
		{"read", "counts", "{}", totals},
		{"listen", "wait", after, initial},
		{"read", "counts", "{}", totals},
		{"listen", "wait", after, changed},
		{"read", "counts", "{}", totals},
		{"listen", "wait", `{"cursor":"` + nextCursor + `"}`, ""},
	}
	want := `{"direct":0,"group":17}` + "\n" + strings.Repeat(totals+"\n", 2) + `{"error":"denied"}` + "\n"
	checkAlertCommand(t, "watch", steps, 1, want)
}

func TestWaitCommand(t *testing.T) {
	const (
		idle   = `{"pending":false,"cursor":"` + firstCursor + `"}`
		active = `{"pending":true,"cursor":"` + nextCursor + `"}`
		after  = `{"cursor":"` + firstCursor + `"}`
		empty  = `{"direct":0,"group":0}`
	)
	t.Run("existing direct delivery", func(t *testing.T) {
		checkAlertCommand(t, "wait", []alertStep{
			{"listen", "wait", "{}", active},
			{"read", "counts", "{}", `{"direct":3,"group":0}`},
		}, 0, `{"direct":3,"group":0}`+"\n")
	})
	t.Run("silent until group delivery", func(t *testing.T) {
		// Stay quiet on an idle timeout and a delivery cleared before the
		// count check. A new post may also arrive after an empty signal.
		checkAlertCommand(t, "wait", []alertStep{
			{"listen", "wait", "{}", idle},
			{"read", "counts", "{}", empty},
			{"listen", "wait", after, idle},
			{"read", "counts", "{}", empty},
			{"listen", "wait", after, active},
			{"read", "counts", "{}", empty},
			{"listen", "wait", `{"cursor":"` + nextCursor + `"}`, idle},
			{"read", "counts", "{}", `{"direct":0,"group":1}`},
		}, 0, `{"direct":0,"group":1}`+"\n")
	})
	t.Run("listen revoked while idle", func(t *testing.T) {
		checkAlertCommand(t, "wait", []alertStep{
			{"listen", "wait", "{}", idle},
			{"read", "counts", "{}", empty},
			{"listen", "wait", after, ""},
		}, 1, `{"error":"denied"}`+"\n")
	})
	t.Run("read denied", func(t *testing.T) {
		checkAlertCommand(t, "wait", []alertStep{
			{"listen", "wait", "{}", active},
			{"read", "counts", "{}", ""},
		}, 1, `{"error":"denied"}`+"\n")
	})
	t.Run("invalid counts", func(t *testing.T) {
		checkAlertCommand(t, "wait", []alertStep{
			{"listen", "wait", "{}", active},
			{"read", "counts", "{}", `{"direct":1,"group":0,"body":"private"}`},
		}, 1, `{"error":"unavailable"}`+"\n")
	})
}

type alertStep struct{ scope, route, request, response string }

func checkAlertCommand(t *testing.T, action string, steps []alertStep, wantCode int, want string) {
	t.Helper()
	var path string
	var p profile
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(requests.Add(1)) - 1
		if i >= 2*len(steps) {
			t.Error("unexpected request")
			w.WriteHeader(403)
			return
		}
		step := steps[i/2]
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+p.Keys[step.scope] {
			t.Error("wrong grant or method")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		data, err := io.ReadAll(r.Body)
		if i%2 == 0 {
			if err != nil || r.URL.RequestURI() != "/api/client/identity" || string(data) != `{"scope":"`+step.scope+`"}` {
				t.Error("missing scope verification")
			}
			json.MarshalWrite(w, p.identity)
			return
		}
		if err != nil || r.URL.RequestURI() != "/api/client/"+step.route || string(data) != step.request {
			t.Error("unexpected operation or body")
		}
		if step.route == "wait" {
			if store, err := openStore(path); err != nil {
				t.Error("listener retained profile lock")
			} else {
				store.Close()
			}
		}
		if step.response == "" {
			http.Error(w, "private diagnostics", 403)
			return
		}
		io.WriteString(w, step.response)
	}))
	port := server.Listener.Addr().(*net.TCPAddr).Port
	path, p = sessionProfile(t, "@alex/nova", port)
	server.Start()
	defer server.Close()
	var out, prompt bytes.Buffer
	args := []string{"-profile", path, "-port", strconv.Itoa(port), action}
	code := Run(args, passPipe(t, sessionPass), &out, &prompt)
	if code != wantCode || out.String() != want || prompt.Len() != 0 || int(requests.Load()) != 2*len(steps) {
		t.Fatalf("%s produced %d stdout and %d stderr bytes, exit %d after %d requests", action, out.Len(), prompt.Len(), code, requests.Load())
	}
}

func TestWaitRejectsInvalidSignals(t *testing.T) {
	for _, body := range []string{
		`{}`, `null`, `{"pending":true}`, `{"cursor":"` + firstCursor + `"}`,
		`{"pending":null,"cursor":"` + firstCursor + `"}`, `{"pending":false,"cursor":null}`,
		`{"pending":false,"cursor":""}`, `{"pending":"false","cursor":"` + firstCursor + `"}`,
		`{"pending":false,"pending":true,"cursor":"` + firstCursor + `"}`,
		`{"pending":true,"cursor":"` + firstCursor + `","count":2}`,
		`{"pending":true,"cursor":"` + firstCursor + `="}`,
		`{"pending":true,"cursor":"` + firstCursor[:42] + `B"}`,
	} {
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			if r.URL.Path == "/api/client/identity" {
				json.MarshalWrite(w, p.identity)
				return
			}
			io.WriteString(w, body)
		})
		if got, err := s.Wait(t.Context(), ""); got != (Signal{}) || err != errUnavailable {
			t.Errorf("accepted invalid signal %s or returned an uncontrolled error %v", body, err)
		}
	}
}

func TestWaitRequiresValidListenIdentityAndCursor(t *testing.T) {
	var requests atomic.Int32
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		requests.Add(1)
		if r.URL.Path != "/api/client/identity" || r.Header.Get("Authorization") != "Bearer "+p.Keys["listen"] {
			t.Error("attempted to wait without verified listen credential")
		}
		p.Address = "@sam/other"
		json.MarshalWrite(w, p.identity)
	})
	s.readKey, s.sendKey = "", ""
	for _, invalid := range []string{firstCursor + "=", firstCursor[:42] + "B", messageID} {
		if _, err := s.Wait(t.Context(), invalid); err != errInput {
			t.Error("accepted malformed cursor")
		}
	}
	if _, err := s.Wait(t.Context(), firstCursor); err != errDenied || requests.Load() != 1 {
		t.Fatal("accepted substituted listen identity or made unexpected requests")
	}
	s.listenKey = ""
	if _, err := s.Wait(t.Context(), ""); err != errDenied || requests.Load() != 1 {
		t.Fatal("accepted missing listen credential")
	}
}

func TestWaitCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		if r.URL.Path == "/api/client/identity" {
			json.MarshalWrite(w, p.identity)
			return
		}
		io.Copy(io.Discard, r.Body)
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			t.Error("request still active after cancellation")
		}
	})
	if _, err := s.Wait(ctx, firstCursor); err != context.Canceled {
		t.Fatal("ignored cancellation")
	}
}

func TestWatchBoundsStalledOutput(t *testing.T) {
	in := passPipe(t, sessionPass)
	path := t.TempDir() + "/missing.age"
	synctest.Test(t, func(t *testing.T) {
		r, w := io.Pipe()
		defer w.Close()
		defer r.Close()
		started := time.Now()
		if Run([]string{"-profile", path, "watch"}, in, w, io.Discard) != 1 {
			t.Error("watch succeeded with a stalled output pipe")
		}
		if time.Since(started) != 5*time.Second {
			t.Error("watch did not bound the stalled write at five seconds")
		}
	})
}

func TestAlertsRequireOnlyTheirOwnGrant(t *testing.T) {
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		switch r.URL.Path {
		case "/api/client/identity":
			json.MarshalWrite(w, p.identity)
		case "/api/client/wait":
			io.WriteString(w, `{"pending":true,"cursor":"`+firstCursor+`"}`)
		case "/api/client/counts":
			io.WriteString(w, `{"direct":92,"group":0}`)
		default:
			t.Error("unexpected operation")
		}
	})
	listenOnly := *s
	listenOnly.readKey, listenOnly.sendKey = "", ""
	if got, err := listenOnly.Wait(t.Context(), ""); err != nil || !got.Pending || got.Cursor != firstCursor {
		t.Fatal("listen alone could not receive a signal")
	}
	s.listenKey, s.sendKey = "", ""
	if got, err := s.Counts(t.Context()); err != nil || got != (Counts{Direct: 92}) {
		t.Fatal("read alone could not get counts")
	}
}

func TestWatchDoesNotInferZeroFromSignal(t *testing.T) {
	var p profile
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		switch requests.Add(1) {
		case 1, 3:
			json.MarshalWrite(w, p.identity)
		case 2:
			io.WriteString(w, `{"pending":false,"cursor":"`+firstCursor+`"}`)
		case 4:
			if r.URL.Path != "/api/client/counts" {
				t.Error("expected a read even on an empty signal")
			}
			panic(http.ErrAbortHandler)
		default:
			t.Error("retried a transport error")
			w.WriteHeader(403)
		}
	}))
	port := server.Listener.Addr().(*net.TCPAddr).Port
	path, p := sessionProfile(t, "@alex/nova", port)
	server.Start()
	defer server.Close()
	var out bytes.Buffer
	code := Run([]string{"-profile", path, "-port", strconv.Itoa(port), "watch"}, passPipe(t, sessionPass), &out, io.Discard)
	if code != 1 || out.String() != `{"error":"unavailable"}`+"\n" || requests.Load() != 4 {
		t.Fatal("inferred empty inbox or failed to stop on connection loss")
	}
}
