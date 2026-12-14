//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	guestHost   = "guest.example:8443"
	guestOrigin = "https://" + guestHost
)

func ingressPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func openIngress(t *testing.T, dir string) (*Server, string) {
	t.Helper()
	port := ingressPort(t)
	s, _, err := StartPersistentWithGuestProxy(demoAssets(), dir, 0, guestOrigin, port, "jerome", "sean")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, fmt.Sprintf("127.0.0.1:%d", port)
}

func rejectIngress(t *testing.T, dir string, port int, origin string, upstream int) {
	t.Helper()
	s, codes, err := StartPersistentWithGuestProxy(demoAssets(), dir, port, origin, upstream, "jerome", "sean")
	if s != nil {
		s.Close()
	}
	if err == nil || s != nil || codes != nil || strings.Contains(err.Error(), dir) || origin != "" && strings.Contains(err.Error(), origin) {
		t.Fatalf("unexpected startup or failure details for %q", origin)
	}
}

func TestIngressBeforeProfileCreation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	port := ingressPort(t)
	for _, origin := range []string{
		"", "http://guest.example", "HTTPS://guest.example", "https://Guest.example", "https://guest.example.",
		"https://localhost", "https://127.0.0.1", "https://[::1]", "https://127.1", "https://guest.0x7f",
		"https://guest.001", "https://guest.example/", "https://guest.example?", "https://guest.example#",
		"https://guest.example/path", "https://secret@guest.example", "https://a%2Eb.example", "https://élève.example",
		"https://xn--a.example", "https://a..example", "https://-a.example", "https://a-.example", "https://a_b.example",
		"https://" + strings.Repeat("a", 64) + ".example", "https://" + strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("b", 62),
		"https://guest.example:", "https://guest.example:443", "https://guest.example:0", "https://guest.example:0080",
		"https://guest.example:+80", "https://guest.example:65536", "https://guest.example:123:45",
	} {
		rejectIngress(t, dir, 0, origin, port)
	}
	for _, upstream := range []int{-1, 0, 65536, port} {
		rejectIngress(t, dir, port, guestOrigin, upstream)
	}
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	bound := busy.Addr().(*net.TCPAddr).Port
	rejectIngress(t, dir, 0, guestOrigin, bound)
	rejectIngress(t, dir, bound, guestOrigin, port)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid origin or port conflict created profile data")
	}
}

func TestIngressPinsOrigin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	s, _ := openIngress(t, dir)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rejectPersistent(t, dir, 0)
	rejectIngress(t, dir, 0, "https://other.example:8443", ingressPort(t))
	rejectIngress(t, dir, 0, "https://guest.example", ingressPort(t))
	s, _ = openIngress(t, dir)
	for _, handle := range []string{"jerome", "sean"} {
		data, err := json.Marshal(readOwner(t, s.http.Handler.(handler).service, handle))
		if err != nil || !bytes.Contains(data, []byte(`"guestOrigin":"https://guest.example:8443"`)) {
			t.Fatal("missing profile origin in owner snapshot")
		}
	}
	local := filepath.Join(t.TempDir(), "profile")
	s, _ = openPersistent(t, local)
	data, err := json.Marshal(readOwner(t, s.http.Handler.(handler).service, "jerome"))
	if err != nil || bytes.Contains(data, []byte("guestOrigin")) {
		t.Fatal("local profile advertised a guest endpoint")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rejectIngress(t, local, 0, guestOrigin, ingressPort(t))
	openPersistent(t, local)
}

func ingressRequest(t *testing.T, addr, path string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), "POST", "http://"+addr+path, strings.NewReader(`{"host":"@jerome/pico","consent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Host = guestHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Agent-Client", "1")
	r.Header.Set("X-Forwarded-Proto", "https")
	return r
}

func TestIngressBoundary(t *testing.T) {
	s, addr := openIngress(t, filepath.Join(t.TempDir(), "profile"))
	h := s.http.Handler.(handler)
	approvedClient(t, h, "jerome", "pico")
	id := readOwner(t, h.service, "jerome").Agents[0].ID
	pass := applyOwner(t, h.service, "jerome", Action{Kind: "guestPass", AgentID: id}, nil)
	const path = "/api/guest/join"
	join := func(addr string) *http.Request {
		r := ingressRequest(t, addr, path)
		r.Header.Set("Authorization", "Bearer "+pass.Handoff.Secret)
		return r
	}
	owner := join(h.host)
	owner.Host = h.host
	exchange(t, owner, 404)
	for _, host := range []string{h.host, addr, "other.example:8443", "guest.example", "Guest.example:8443"} {
		r := join(addr)
		r.Host = host
		r.Header.Set("X-Forwarded-Host", guestHost)
		r.Header.Set("Forwarded", "host="+guestHost+";proto=https")
		exchange(t, r, 403)
	}
	for _, values := range [][]string{nil, {"http"}, {"HTTPS"}, {"https, https"}, {"https", "https"}} {
		r := join(addr)
		r.Header["X-Forwarded-Proto"] = values
		r.Header.Set("Forwarded", "proto=https")
		exchange(t, r, 403)
	}
	for _, route := range []string{"/", "/assets/app.js", "/approvals", sessionPath, "/api/auth/begin", jeromePath, "/api/client/identity", "/api/guest", path + "?x=y", "/api/guest/%6aoin"} {
		r := ingressRequest(t, addr, route)
		if !strings.HasPrefix(route, "/api/guest/") {
			r.Method = "GET"
		}
		exchange(t, r, 404)
	}
	r := join(addr)
	r.Header.Set("Cookie", "browser=true")
	exchange(t, r, 403)
	exchange(t, join(addr), 200)
	exchange(t, join(addr), 403)
	exchange(t, request(t, s, "GET", "/", ""), 200)
}

// Expect: 100-continue lets the test know the server admitted each request
// and started reading its body, without timing races or a test-only hook.
func TestIngressConcurrencyAndShutdown(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	s, addr := openIngress(t, dir)
	for range 8 {
		c, err := net.DialTimeout("tcp4", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprintf(c, "POST /api/guest/status HTTP/1.1\r\nHost: %s\r\nX-Forwarded-Proto: https\r\nX-Agent-Client: 1\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 2\r\nExpect: 100-continue\r\n\r\n", guestHost, clientFixture().send)
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil || resp.StatusCode != 100 {
			t.Fatal("request not admitted", err)
		}
		resp.Body.Close()
	}
	exchange(t, ingressRequest(t, addr, "/api/guest/status"), 429)
	exchange(t, request(t, s, "GET", "/", ""), 200)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{addr, s.http.Handler.(handler).host} {
		if c, err := net.DialTimeout("tcp4", endpoint, time.Second); err == nil {
			c.Close()
			t.Fatal("endpoint still accepting after shutdown")
		}
	}
	openIngress(t, dir)
}

func TestIngressBurstAndRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newGuestIngress(guestHost, nil)
		send := func(want int) {
			t.Helper()
			// Even unauthenticated requests consume the shared budget.
			r := guestRequest("status", "", "{}")
			r.Host = guestHost
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("X-Forwarded-For", clientFixture().read)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("got %d, want %d", w.Code, want)
			}
		}
		for range 30 {
			send(401)
		}
		send(429)
		time.Sleep(99 * time.Millisecond)
		send(429)
		time.Sleep(time.Millisecond)
		send(401)
		send(429)
	})
}

func TestIngressCanonicalDNSOrigins(t *testing.T) {
	for _, origin := range []string{
		"https://ab--c.example", "https://xn--bcher-kva.example",
		"https://relay.12ab:1", "https://a.b:65535",
	} {
		if !validGuestOrigin(origin) {
			t.Errorf("rejected canonical guest origin %s", origin)
		}
	}
}
