package pilot

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startTestServer(t *testing.T, g *Gate) *Server {
	t.Helper()
	s, err := Start(g)
	if err != nil {
		t.Fatal("server startup failed")
	}
	t.Cleanup(func() {
		if s.Close() != nil {
			t.Error("server cleanup failed")
		}
	})
	return s
}

func exchange(t *testing.T, s *Server, method, path, token, body string, want int, result any) *tls.ConnectionState {
	t.Helper()
	client, base := s.Client()
	req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal("request setup failed")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal("HTTPS exchange failed")
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("status %d, want %d", res.StatusCode, want)
	}
	if result != nil && json.NewDecoder(res.Body).Decode(result) != nil {
		t.Fatal("response decoding failed")
	}
	return res.TLS
}

func expectUntrusted(t *testing.T, client *http.Client, base string) {
	t.Helper()
	res, err := client.Get(base)
	if res != nil {
		res.Body.Close()
	}
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &unknown) {
		t.Fatal("expected an untrusted certificate")
	}
}

func TestLocalTLS(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	g := testGate(t, time.Minute, time.Minute)
	a := enroll(t, g, "a")
	enroll(t, g, "b")
	s := startTestServer(t, g)
	client, base := s.Client()
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		t.Fatal("expected IPv4 loopback HTTPS")
	}
	tr := client.Transport.(*http.Transport)
	if client.Timeout <= 5*time.Second || tr.Proxy != nil || tr.TLSClientConfig.InsecureSkipVerify ||
		tr.TLSClientConfig.RootCAs == nil || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 ||
		client.CheckRedirect == nil || client.CheckRedirect(&http.Request{}, nil) != http.ErrUseLastResponse {
		t.Fatal("client protections missing")
	}
	h := s.current.http
	if h.ReadHeaderTimeout <= 0 || h.ReadTimeout <= 0 || h.WriteTimeout <= 5*time.Second ||
		h.IdleTimeout <= 0 || h.MaxHeaderBytes <= 0 || h.TLSConfig.MinVersion < tls.VersionTLS12 ||
		h.ErrorLog == nil || h.ErrorLog.Writer() != io.Discard {
		t.Fatal("server protections missing")
	}
	state := exchange(t, s, "GET", "/v1/inbox", a.Mailbox, "", 200, nil)
	if state == nil || state.Version < tls.VersionTLS12 || len(state.VerifiedChains) == 0 {
		t.Fatal("missing verified TLS connection")
	}
	leaf := state.PeerCertificates[0]
	if len(leaf.IPAddresses) != 1 || leaf.VerifyHostname("127.0.0.1") != nil || len(leaf.DNSNames) != 0 {
		t.Fatal("unexpected certificate identity")
	}
	exchange(t, s, "POST", "/admin/stop", a.Mailbox, "", 404, nil)
	// System trust must still reject this certificate even after successful use.
	system := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer system.CloseIdleConnections()
	expectUntrusted(t, system, base)
	other := startTestServer(t, testGate(t, time.Minute, time.Minute))
	_, otherBase := other.Client()
	expectUntrusted(t, client, otherBase)
}

func checkListenerGone(t *testing.T, base string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", strings.TrimPrefix(base, "https://"), time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("old listener accepted a connection")
	}
}

func startWait(t *testing.T, s *Server, g *Gate, token string) <-chan int {
	t.Helper()
	client, base := s.Client()
	req, err := http.NewRequestWithContext(t.Context(), "GET", base+"/v1/wait", nil)
	if err != nil {
		t.Fatal("wait setup failed")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	finished := make(chan int, 1)
	go func() {
		res, err := client.Do(req)
		if err != nil {
			finished <- 0
			return
		}
		res.Body.Close()
		finished <- res.StatusCode
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	deadline := time.After(3 * time.Second)
	for !g.Waiting("a") {
		select {
		case <-tick.C:
		case <-finished:
			t.Fatal("wait ended before admission")
		case <-deadline:
			t.Fatal("wait was never admitted")
		}
	}
	return finished
}

func checkInterrupted(t *testing.T, finished <-chan int, g *Gate) {
	t.Helper()
	select {
	case status := <-finished:
		if (status != 0 && status != 401) || g.Waiting("a") {
			t.Fatalf("wait not interrupted cleanly, status %d", status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait still open")
	}
}

func TestRestart(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	g := testGate(t, time.Minute, time.Minute)
	deadline := g.deadline
	a, b := enroll(t, g, "a"), enroll(t, g, "b")
	s := startTestServer(t, g)
	old, base := s.Client()
	store := s.current.store
	var sent struct{ ID int64 }
	exchange(t, s, "POST", "/v1/messages", a.Mailbox, `{"to":"b","key":"test","body":"test"}`, 201, &sent)
	fresh, err := g.Rotate("b", false)
	if err != nil {
		t.Fatal("rotation failed")
	}
	wait := startWait(t, s, g, a.Wait)
	if s.Restart() != nil {
		t.Fatal("restart failed")
	}
	checkInterrupted(t, wait, g)
	client, newBase := s.Client()
	if newBase != base { // The OS can reuse the previous ephemeral port.
		checkListenerGone(t, base)
	}
	if client == old || s.current.store == store || g.deadline != deadline {
		t.Fatal("restart did not replace service resources while preserving the deadline")
	}
	if _, err := store.Pending(t.Context(), "b"); err == nil {
		t.Fatal("previous store still open")
	}
	expectUntrusted(t, old, newBase)
	exchange(t, s, "GET", "/v1/inbox", b.Mailbox, "", 401, nil)
	var inbox struct{ Items []struct{ ID int64 } }
	exchange(t, s, "GET", "/v1/inbox", fresh, "", 200, &inbox)
	if sent.ID <= 0 || len(inbox.Items) != 1 || inbox.Items[0].ID != sent.ID {
		t.Fatal("restart lost pending mail")
	}
}

func TestCleanup(t *testing.T) {
	for _, action := range []string{"close", "stop", "expiry"} {
		t.Run(action, func(t *testing.T) {
			parent := t.TempDir()
			t.Setenv("TMPDIR", parent)
			sibling := filepath.Join(parent, "keep")
			if os.Mkdir(sibling, 0700) != nil {
				t.Fatal("sibling setup failed")
			}
			g := testGate(t, time.Minute, time.Minute)
			a := enroll(t, g, "a")
			enroll(t, g, "b")
			s := startTestServer(t, g)
			_, base := s.Client()
			dir := s.dir
			info, err := os.Stat(dir)
			if err != nil || filepath.Dir(dir) != parent || info.Mode().Perm() != 0700 {
				t.Fatal("expected a private directory")
			}
			for _, suffix := range []string{"", "-wal", "-shm"} {
				if _, err := os.Stat(filepath.Join(dir, "mailbox.db"+suffix)); err != nil {
					t.Fatal("missing database or sidecar")
				}
			}
			wait := startWait(t, s, g, a.Wait)
			switch action {
			case "close":
				go s.Close()
			case "stop":
				g.Stop()
			case "expiry":
				// Fire the real trial timer as soon as the wait has been admitted.
				g.timer.Reset(0)
			}
			select {
			case <-s.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup timed out")
			}
			checkInterrupted(t, wait, g)
			checkListenerGone(t, base)
			checkAdmission(t, g, a.Mailbox, false, 401)
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("private directory remains")
			}
			if _, err := os.Stat(sibling); err != nil {
				t.Fatal("unrelated directory removed")
			}
			if s.Close() != nil || s.Restart() == nil {
				t.Fatal("closed server changed state")
			}
		})
	}

	t.Run("startup failure", func(t *testing.T) {
		parent := t.TempDir()
		t.Setenv("TMPDIR", parent)
		g := testGate(t, time.Minute, time.Minute)
		g.Stop()
		if s, err := Start(g); err == nil {
			s.Close()
			t.Fatal("started a stopped trial")
		}
		if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
			t.Fatal("failed startup left data")
		}
	})
}

func TestCleanupDuringRestart(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	g := testGate(t, time.Minute, time.Minute)
	a := enroll(t, g, "a")
	enroll(t, g, "b")
	s := startTestServer(t, g)
	wait := startWait(t, s, g, a.Wait)
	restarted := make(chan error, 1)
	go func() { restarted <- s.Restart() }()
	g.Stop()
	select {
	case err := <-restarted:
		if err != nil && !errors.Is(err, errUnavailable) {
			t.Fatal("unexpected restart error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("restart blocked on shutdown")
	}
	select {
	case <-s.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown blocked on restart")
	}
	checkInterrupted(t, wait, g)
	if s.Close() != nil {
		t.Fatal("normal stop reported a cleanup failure")
	}
}
