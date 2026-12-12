package pilot

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"agent-messenger/internal/api"
	"agent-messenger/internal/mailbox"
)

func testGate(t *testing.T, lifetime, ttl time.Duration) *Gate {
	t.Helper()
	g, err := NewGate(lifetime, ttl)
	if err != nil {
		t.Fatal("gate creation failed")
	}
	t.Cleanup(g.Stop)
	return g
}

func enroll(t *testing.T, g *Gate, agent string) Credentials {
	t.Helper()
	c, err := g.Enroll(agent)
	if err != nil {
		t.Fatal("enrollment failed")
	}
	return c
}

func checkAdmission(t *testing.T, g *Gate, token string, waitOnly bool, want int) {
	t.Helper()
	grant, status := g.Admit(t.Context(), token, waitOnly)
	if status == 0 {
		defer grant.Release()
	}
	if status != want {
		t.Fatalf("admission status %d, want %d", status, want)
	}
}

func TestEnrollment(t *testing.T) {
	g := testGate(t, time.Minute, time.Minute)
	if _, err := g.Enroll("c"); err == nil {
		t.Fatal("unexpected owner enrolled")
	}
	a := enroll(t, g, "a")
	if _, err := g.Enroll("a"); err == nil {
		t.Fatal("duplicate enrollment")
	}
	if _, err := g.Rotate("b", false); err == nil || g.Revoke("c", true) == nil || g.Withdraw("b") == nil {
		t.Fatal("unenrolled owner changed authority")
	}
	checkAdmission(t, g, a.Mailbox, false, 403)
	checkAdmission(t, g, a.Wait, true, 403)
	b := enroll(t, g, "b")
	checkAdmission(t, g, "unknown", false, 401)
	checkAdmission(t, g, a.Mailbox, true, 403)
	checkAdmission(t, g, b.Wait, false, 403)
	for agent, c := range map[string]Credentials{"a": a, "b": b} {
		for waitOnly, token := range map[bool]string{false: c.Mailbox, true: c.Wait} {
			grant, status := g.Admit(t.Context(), token, waitOnly)
			if status != 0 || grant.Agent != agent || token == "" {
				t.Fatal("credential did not identify its owner")
			}
			grant.Release()
		}
	}
	if g.Withdraw("a") != nil {
		t.Fatal("withdrawal failed")
	}
	select {
	case <-g.Done():
		t.Fatal("withdrawal ended denial checks")
	default:
	}
	checkAdmission(t, g, a.Mailbox, false, 403)
	checkAdmission(t, g, b.Wait, true, 403)
	if _, err := g.Rotate("b", true); err == nil {
		t.Fatal("rotation reopened withdrawn pair")
	}
	if _, err := g.Enroll("a"); err == nil {
		t.Fatal("re-enrolled after withdrawal")
	}
}

func TestRevocation(t *testing.T) {
	g := testGate(t, time.Minute, time.Minute)
	a := enroll(t, g, "a")
	b := enroll(t, g, "b")
	old, status := g.Admit(t.Context(), a.Mailbox, false)
	if status != 0 {
		t.Fatal("initial admission failed")
	}
	defer old.Release()
	fresh, err := g.Rotate("a", false)
	if err != nil {
		t.Fatal("rotation failed")
	}
	if old.Do(func() { t.Fatal("superseded grant ran") }) != 401 {
		t.Fatal("superseded grant not rejected")
	}
	checkAdmission(t, g, a.Mailbox, false, 401)
	checkAdmission(t, g, fresh, false, 0)
	if g.Revoke("a", false) != nil || g.Revoke("b", true) != nil {
		t.Fatal("revocation failed")
	}
	checkAdmission(t, g, fresh, false, 401)
	checkAdmission(t, g, b.Wait, true, 401)
	checkAdmission(t, g, a.Wait, true, 0)
	checkAdmission(t, g, b.Mailbox, false, 0)
}

func TestExpiry(t *testing.T) {
	if _, err := NewGate(0, time.Second); err == nil {
		t.Fatal("accepted zero lifetime")
	}
	if _, err := NewGate(time.Second, -time.Second); err == nil {
		t.Fatal("accepted negative credential lifetime")
	}
	synctest.Test(t, func(t *testing.T) {
		g := testGate(t, 3*time.Second, 2*time.Second)
		a := enroll(t, g, "a")
		enroll(t, g, "b")
		grant, status := g.Admit(t.Context(), a.Mailbox, false)
		if status != 0 {
			t.Fatal("initial admission failed")
		}
		defer grant.Release()
		time.Sleep(2 * time.Second)
		checkAdmission(t, g, a.Mailbox, false, 401)
		if grant.Do(func() { t.Fatal("expired grant ran") }) != 401 {
			t.Fatal("expired grant not rejected")
		}
		fresh, err := g.Rotate("a", false)
		if err != nil {
			t.Fatal("could not refresh expired credential")
		}
		checkAdmission(t, g, fresh, false, 0)
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case <-g.Done():
		default:
			t.Fatal("rotation extended trial")
		}
		checkAdmission(t, g, fresh, false, 401)
		if _, err := g.Rotate("a", false); err == nil {
			t.Fatal("rotated after expiry")
		}
		g.Stop()
		g.Stop()
	})
}

func TestLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := testGate(t, time.Minute, time.Minute)
		a := enroll(t, g, "a")
		b := enroll(t, g, "b")
		wait, status := g.Admit(t.Context(), a.Wait, true)
		if status != 0 || !g.Waiting("a") || g.Waiting("b") {
			t.Fatal("missing or misattributed wait")
		}
		checkAdmission(t, g, a.Wait, true, 429)
		wait.Release()
		checkAdmission(t, g, a.Wait, true, 0)
		checkAdmission(t, g, a.Wait, false, 403)
		for range 26 {
			checkAdmission(t, g, a.Mailbox, false, 0)
		}
		fresh, err := g.Rotate("a", false)
		if err != nil {
			t.Fatal("rotation failed")
		}
		checkAdmission(t, g, fresh, false, 429)
		checkAdmission(t, g, b.Mailbox, false, 0)
		for i := range 88 {
			checkAdmission(t, g, strconv.Itoa(i), false, 401)
		}
		checkAdmission(t, g, "unknown", false, 429)
		checkAdmission(t, g, b.Mailbox, false, 429)
		time.Sleep(time.Second)
		checkAdmission(t, g, fresh, false, 0)
		checkAdmission(t, g, b.Mailbox, false, 0)
	})
}

func gateStore(t *testing.T) *mailbox.Store {
	t.Helper()
	store, err := mailbox.Open(filepath.Join(t.TempDir(), "mailbox.db"))
	if err != nil {
		t.Fatal("store open failed")
	}
	t.Cleanup(func() {
		if store.Close() != nil {
			t.Error("store close failed")
		}
	})
	return store
}

func gateRequest(t *testing.T, h http.Handler, token, method, route string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	req := httptest.NewRequestWithContext(ctx, method, route, body)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	go h.ServeHTTP(w, req)
	synctest.Wait()
	return w
}

func checkDenied(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("denial status %d, want empty uncached %d", w.Code, want)
	}
}

func TestWithdrawDuringUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := testGate(t, time.Minute, time.Minute)
		a := enroll(t, g, "a")
		b := enroll(t, g, "b")
		store := gateStore(t)
		h := api.NewAuthorized(store, g.Admit, api.Timing{})
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		w := gateRequest(t, h, a.Mailbox, "POST", "/v1/messages", reader)
		if _, err := io.WriteString(writer, `{"to":"b",`); err != nil {
			t.Fatal("initial upload failed")
		}
		if g.Withdraw("b") != nil {
			t.Fatal("withdrawal failed")
		}
		if _, err := io.WriteString(writer, `"key":"one","body":"test"}`); err != nil {
			t.Fatal("finishing upload failed")
		}
		writer.Close()
		synctest.Wait()
		checkDenied(t, w, 403)
		checkDenied(t, gateRequest(t, h, b.Mailbox, "GET", "/v1/inbox", nil), 403)
		checkDenied(t, gateRequest(t, h, a.Mailbox, "POST", "/v1/messages", strings.NewReader(`{"to":"b","key":"two","body":"test"}`)), 403)
		rows, err := store.Pending(t.Context(), "b")
		if err != nil || len(rows) != 0 {
			t.Fatal("denied upload changed inbox")
		}
	})
}

func TestInterruptWait(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{
		{"rotation", 401}, {"revocation", 401}, {"expiry", 401}, {"withdrawal", 403}, {"stop", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := testGate(t, time.Minute, time.Second)
				a := enroll(t, g, "a")
				b := enroll(t, g, "b")
				h := api.NewAuthorized(gateStore(t), g.Admit, api.Timing{Interval: time.Minute, Timeout: time.Minute})
				w := gateRequest(t, h, b.Wait, "GET", "/v1/wait", nil)
				if !g.Waiting("b") {
					t.Fatal("wait did not start")
				}
				checkDenied(t, gateRequest(t, h, b.Wait, "GET", "/v1/wait", nil), 429)
				other := gateRequest(t, h, a.Wait, "GET", "/v1/wait", nil)
				if !g.Waiting("a") {
					t.Fatal("owners could not wait independently")
				}
				if g.Revoke("b", false) != nil || g.Revoke("a", true) != nil {
					t.Fatal("unrelated revocation failed")
				}
				synctest.Wait()
				checkDenied(t, other, 401)
				if g.Waiting("a") || !g.Waiting("b") {
					t.Fatal("revocation interrupted the wrong waits")
				}
				var err error
				switch tc.name {
				case "rotation":
					_, err = g.Rotate("b", true)
				case "revocation":
					err = g.Revoke("b", true)
				case "expiry":
					time.Sleep(time.Second)
				case "withdrawal":
					err = g.Withdraw("a")
				case "stop":
					g.Stop()
					select {
					case <-g.Done():
					default:
						t.Fatal("stop did not signal completion")
					}
				}
				if err != nil {
					t.Fatal("authority change failed")
				}
				synctest.Wait()
				checkDenied(t, w, tc.want)
				if g.Waiting("b") {
					t.Fatal("wait slot leaked")
				}
				if tc.name == "revocation" {
					send := strings.NewReader(`{"to":"b","key":"three","body":"test"}`)
					if post := gateRequest(t, h, a.Mailbox, "POST", "/v1/messages", send); post.Code != 201 {
						t.Fatalf("unaffected mailbox send returned %d", post.Code)
					}
				}
			})
		})
	}
}

func TestWithdrawBeforeReadyDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := testGate(t, time.Minute, time.Minute)
		enroll(t, g, "a")
		b := enroll(t, g, "b")
		store := gateStore(t)
		if _, _, err := store.Send(t.Context(), "a", "b", "one", "test"); err != nil {
			t.Fatal("seeding inbox failed")
		}
		// Interrupt after the successful poll, immediately before the real recheck.
		admit := func(ctx context.Context, token string, waitOnly bool) (api.Grant, int) {
			grant, status := g.Admit(ctx, token, waitOnly)
			do := grant.Do
			grant.Do = func(f func()) int {
				if g.Withdraw("a") != nil {
					t.Error("withdrawal failed")
				}
				return do(f)
			}
			return grant, status
		}
		h := api.NewAuthorized(store, admit, api.Timing{})
		checkDenied(t, gateRequest(t, h, b.Wait, "GET", "/v1/wait", nil), 403)
	})
}

func TestSharedLimitIncludesInvalidAuthorization(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := testGate(t, time.Minute, time.Minute)
		a := enroll(t, g, "a")
		enroll(t, g, "b")
		h := api.NewAuthorized(gateStore(t), g.Admit, api.Timing{})
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		valid := "Bearer " + a.Mailbox
		routes := []struct{ method, path string }{
			{"GET", "/v1/inbox"},
			{"POST", "/v1/messages"},
			{"GET", "/v1/messages/1"},
			{"POST", "/v1/messages/1/ack"},
			{"GET", "/v1/wait"},
		}
		// Six rounds of 5 routes and 4 invalid forms consume exactly 120 attempts.
		for round := range 7 {
			want := 401
			if round == 6 {
				want = 429
			}
			for _, route := range routes {
				for _, values := range [][]string{nil, {"Basic invalid"}, {valid, valid}, {"Bearer unknown"}} {
					req := httptest.NewRequestWithContext(ctx, route.method, route.path, nil)
					for _, value := range values {
						req.Header.Add("Authorization", value)
					}
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					checkDenied(t, w, want)
				}
			}
		}
		checkDenied(t, gateRequest(t, h, a.Mailbox, "GET", "/v1/inbox", nil), 429)
		time.Sleep(time.Second)
		if w := gateRequest(t, h, a.Mailbox, "GET", "/v1/inbox", nil); w.Code != 200 {
			t.Fatalf("inbox after window reset returned %d", w.Code)
		}
	})
}
