package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// testAdmission gives each request a separate release counter and uses the
// fixture identity and scope for the supplied bearer token.
func testAdmission(t *testing.T, grantContext context.Context, status *atomic.Int32) Admit {
	t.Helper()
	tokens := fixtureTokens()
	return func(ctx context.Context, token string, waitOnly bool) (Grant, int) {
		principal, ok := tokens[token]
		if !ok {
			return Grant{}, http.StatusUnauthorized
		}
		if principal.WaitOnly != waitOnly {
			return Grant{}, http.StatusForbidden
		}
		if grantContext != nil {
			ctx = grantContext
		}
		released := 0
		t.Cleanup(func() {
			if released != 1 {
				t.Errorf("grant released %d times, want once", released)
			}
		})
		return Grant{
			Agent: principal.Agent, Context: ctx,
			Do: func(f func()) int {
				denial := int(status.Load())
				if denial == 0 {
					f()
				}
				return denial
			},
			Release: func() { released++ },
		}, 0
	}
}

func TestGuardedSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := fixtureStore(t)
		var status atomic.Int32
		h := NewAuthorized(store, testAdmission(t, nil, &status), Timing{})
		body, writer := io.Pipe()
		defer body.Close()
		defer writer.Close()
		req := httptest.NewRequest("POST", "/v1/messages", body)
		req.Header.Set("Authorization", "Bearer "+mailA)
		w := httptest.NewRecorder()
		go h.ServeHTTP(w, req)
		if _, err := io.WriteString(writer, `{"to":"b",`); err != nil {
			t.Fatal("initial request body write failed")
		}
		synctest.Wait()
		status.Store(http.StatusUnauthorized)
		if _, err := io.WriteString(writer, `"key":"seed","body":"Blue kite"}`); err != nil {
			t.Fatal("remaining request body write failed")
		}
		writer.Close()
		synctest.Wait()
		if w.Code != 401 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("interrupted send returned status %d and %d bytes", w.Code, w.Body.Len())
		}
		rows, err := store.Pending(t.Context(), "b")
		if err != nil || len(rows) != 0 {
			t.Fatal("interrupted send must leave an empty inbox")
		}
	})
}

func TestGuardedReadInboxAck(t *testing.T) {
	store := fixtureStore(t)
	if _, _, err := store.Send(t.Context(), "a", "b", "seed", "Blue kite"); err != nil {
		t.Fatal("inbox setup failed")
	}
	var status atomic.Int32
	status.Store(http.StatusForbidden)
	h := NewAuthorized(store, testAdmission(t, nil, &status), Timing{})
	auth := "Bearer " + mailB
	checkHTTP(t, h, "GET", "/v1/messages/1", "", 403, "", auth)
	checkHTTP(t, h, "GET", "/v1/inbox", "", 403, "", auth)
	checkHTTP(t, h, "POST", "/v1/messages/1/ack", "", 403, "", auth)
	checkHTTP(t, h, "GET", "/v1/messages", "", 405, "", auth)
	rows, err := store.Pending(t.Context(), "b")
	if err != nil || len(rows) != 1 || rows[0].ID != 1 {
		t.Fatal("denied acknowledgement must leave the message pending")
	}
}

func TestGuardedWait(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		name := "ready"
		if cancelled {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := fixtureStore(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var status atomic.Int32
				timing := Timing{Interval: time.Second, Timeout: time.Hour}
				h := NewAuthorized(store, testAdmission(t, ctx, &status), timing)
				req := httptest.NewRequest("GET", "/v1/wait", nil)
				req.Header.Set("Authorization", "Bearer "+waitB)
				w := httptest.NewRecorder()
				done := make(chan struct{})
				go func() {
					defer close(done)
					h.ServeHTTP(w, req)
				}()
				synctest.Wait()
				status.Store(http.StatusForbidden)
				if cancelled {
					cancel()
				} else if _, _, err := store.Send(t.Context(), "a", "b", "seed", "Blue kite"); err != nil {
					t.Fatal("wait notification setup failed")
				}
				maxDelay := timing.Interval
				if cancelled {
					maxDelay = 0
				}
				start := time.Now()
				<-done
				if time.Since(start) > maxDelay {
					t.Fatal("wait did not finish on cancellation or the next poll")
				}
				if w.Code != 403 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("withdrawn wait returned status %d and %d bytes", w.Code, w.Body.Len())
				}
			})
		})
	}
}

func TestInvalidAuthorizationWithEmptyFixture(t *testing.T) {
	h := New(fixtureStore(t), map[string]Principal{"": {Agent: "a"}}, Timing{})
	for _, route := range []string{"/v1/inbox", "/v1/wait"} {
		for _, values := range [][]string{nil, {"Bearer "}, {"Bearer first", "Bearer second"}} {
			req := httptest.NewRequest("GET", route, nil)
			for _, value := range values {
				req.Header.Add("Authorization", value)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != 401 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("invalid authorization returned %d, want empty uncached 401", w.Code)
			}
		}
	}
}
