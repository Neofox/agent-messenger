//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProfileBoundary(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "agent.age")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal("fixture setup")
		}
	}
	reject := func(path string) {
		t.Helper()
		if s, err := openStore(path); err == nil {
			s.Close()
			t.Fatal("accepted unsafe path")
		}
	}
	must(os.Chmod(dir, 0755))
	reject(file)
	must(os.Chmod(dir, 0700))
	reject(filepath.Join(dir, "missing", "file"))
	reject(dir + "/untrusted/../file")
	link := filepath.Join(dir, "alias")
	must(os.Symlink(dir, link))
	reject(filepath.Join(link, "file"))
	reject(link)
	marker := filepath.Join(dir, "registry.db")
	reject(marker) // Creating this path would make its next open fail as a dashboard tree.
	must(os.WriteFile(marker, nil, 0600))
	reject(file)
	must(os.Remove(marker))
	s, err := openStore(file)
	must(err)
	reject(file)
	// Creation must not clobber a file placed at the path during enrollment.
	must(os.WriteFile(file, []byte("existing"), 0600))
	p, err := newProfile("@alex/nova", 7373)
	must(err)
	if s.save(p, "fixture private phrase") == nil {
		t.Fatal("overwrote enrollment")
	}
	s.Close()
	if data, _ := os.ReadFile(file); string(data) != "existing" {
		t.Fatal("modified existing file")
	}
	must(os.Chmod(file, 0644))
	reject(file)
	must(os.Chmod(file, 0600))
	must(os.Link(file, filepath.Join(dir, "copy")))
	reject(file)
}

func TestEncryptedProfile(t *testing.T) {
	const pass = "private test fixture"
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("private fixture")
	}
	path := filepath.Join(dir, "client")
	s, err := openStore(path)
	if err != nil {
		t.Fatal("open profile")
	}
	p, err := newProfile("@alex/nova", 7373)
	if err != nil || s.save(p, pass) != nil {
		t.Fatal("create profile")
	}
	s.Close()
	raw, _ := os.ReadFile(path)
	info, err := os.Stat(path)
	if err != nil || info.Mode() != 0600 || !bytes.HasPrefix(raw, []byte("age-encryption.org/v1")) {
		t.Fatal("unsafe profile")
	}
	for _, key := range p.Keys {
		if bytes.Contains(raw, []byte(key)) {
			t.Fatal("plaintext key")
		}
	}
	s, err = openStore(path)
	if err != nil {
		t.Fatal("reopen profile")
	}
	defer s.Close()
	if _, err = s.load(pass, 7374); err == nil {
		t.Fatal("accepted wrong port")
	}
	if err := os.WriteFile(path, raw[:len(raw)-1], 0600); err != nil {
		t.Fatal("fixture corruption")
	}
	if _, err = s.load(pass, 7373); err == nil {
		t.Fatal("accepted truncated ciphertext")
	}
}

func TestTransportRefusesUnsafeResponses(t *testing.T) {
	var forwarded atomic.Bool
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Store(true) }))
	defer sink.Close()
	t.Setenv("HTTP_PROXY", sink.URL)
	const validID = "AAAAAAAAAAAAAAAAAAAAAA"
	const good = `{"id":"` + validID + `"}`
	for _, bad := range []string{
		"redirect", "wrong type", "cacheable", "error",
		good + good, good + strings.Repeat(" ", 1<<20),
		`{"id":"` + validID + `","id":"` + validID + `"}`,
		`{"ID":"` + validID + `"}`,
		`{"body":"unexpected","id":"` + validID + `"}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			switch bad {
			case "redirect":
				http.Redirect(w, r, sink.URL, 307)
				return
			case "wrong type":
				w.Header().Set("Content-Type", "text/html")
			case "cacheable":
				w.Header().Del("Cache-Control")
			case "error":
				w.WriteHeader(500)
			default:
				io.WriteString(w, bad)
				return
			}
			io.WriteString(w, good)
		}))
		c := client{port: server.Listener.Addr().(*net.TCPAddr).Port}
		var out struct {
			ID string `json:"id"`
		}
		err := c.post(t.Context(), "send", strings.Repeat("A", 43), struct{}{}, &out)
		server.Close()
		if err == nil || forwarded.Load() {
			t.Fatal("accepted or forwarded an unsafe response")
		}
	}
}

func TestAckRejectsUntrustedEcho(t *testing.T) {
	const thread, message = "-AAAAAAAAAAAAAAAAAAAAA", "--AAAAAAAAAAAAAAAAAAAA"
	const fields = `"threadId":"` + thread + `","id":"` + message + `"`
	for name, body := range map[string]string{
		"wrong thread":  `{"threadId":"` + message + `","id":"` + message + `"}`,
		"wrong message": `{"threadId":"` + thread + `","id":"` + thread + `"}`,
		"missing":       `{"threadId":"` + thread + `"}`,
		"extra":         `{` + fields + `,"body":"unexpected"}`,
		"duplicate":     `{` + fields + `,"id":"` + message + `"}`,
		"malformed":     `{` + fields,
		"null":          `null`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				io.WriteString(w, body)
			}))
			defer server.Close()
			c := client{port: server.Listener.Addr().(*net.TCPAddr).Port}
			if out, err := confirm(t.Context(), c, "ack", strings.Repeat("A", 43), messageTarget{thread, message}); err != errUnavailable || out != nil {
				t.Fatal("accepted an unsafe acknowledgement")
			}
		})
	}
}

func TestIncomingPeerAddresses(t *testing.T) {
	const thread, message = "-AAAAAAAAAAAAAAAAAAAAA", "--AAAAAAAAAAAAAAAAAAAA"
	for peer, valid := range map[string]bool{
		"@sam/reviewer": true, "@alex/nova": true, "@sam/muse": true,
		"@alex/muse": true, "@alex/scout": true, "@sam/system": true,
		"@alex/local": false, "@other/agent": true, "@-other/agent": false, "@sam/Nova": false,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			origin := "trusted"
			if strings.HasPrefix(peer, "@alex/") {
				origin = "internal"
			}
			fields := `"threadId":"` + thread + `","id":"` + message + `","from":"` + peer + `","at":"2026-12-13T00:00:00Z","replyTo":"","origin":"` + origin + `","kind":"note","type":"message"`
			if r.URL.Path == "/api/client/read" {
				io.WriteString(w, `{`+fields+`,"body":"fixture"}`)
				return
			}
			io.WriteString(w, `{"items":[{`+fields+`}],"remaining":0}`)
		}))
		c := client{port: server.Listener.Addr().(*net.TCPAddr).Port, local: "@alex/local"}
		_, inboxErr := c.inbox(t.Context(), "key", nil)
		_, readErr := c.read(t.Context(), "key", thread, message)
		server.Close()
		if (inboxErr == nil) != valid || (readErr == nil) != valid {
			t.Errorf("incorrect peer address validation for %s", peer)
		}
	}
}

func TestContactResponseShapes(t *testing.T) {
	const thread = "-AAAAAAAAAAAAAAAAAAAAA"
	const fields = `"threadId":"` + thread + `","peer":"@sam/nova","state":"pending"`
	const link = "{" + fields + "}"
	for name, body := range map[string]string{
		"invalid ID":       strings.Replace(link, thread, "bad", 1),
		"unexpected state": strings.Replace(link, "pending", "proposed", 1),
		"substituted peer": strings.Replace(link, "@sam/nova", "@other/nova", 1),
		"self":             strings.Replace(link, "@sam/nova", "@alex/local", 1),
		"invalid name":     strings.Replace(link, "@sam/nova", "@sam/Nova", 1),
		"extra":            `{` + fields + `,"body":"fixture"}`,
		"missing":          `{"peer":"@sam/nova","threadId":"` + thread + `"}`,
		"duplicate":        `{` + fields + `,"state":"active"}`,
		"null":             `null`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				if r.URL.Path == "/api/client/start" {
					io.WriteString(w, body)
					return
				}
				io.WriteString(w, `{"items":[`+body+`]}`)
			}))
			defer server.Close()
			c := client{port: server.Listener.Addr().(*net.TCPAddr).Port, local: "@alex/local"}
			if got, err := c.start(t.Context(), "key", "@sam/nova", "one", "fixture"); err != errUnavailable || got != nil {
				t.Fatal("accepted invalid start")
			}
			if name == "substituted peer" {
				// start is bound to an exact peer. threads can list any valid owner.
				if got, err := c.threads(t.Context(), "key"); err != nil || got == nil {
					t.Fatal("rejected configured owner")
				}
				return
			}
			if got, err := c.threads(t.Context(), "key"); err != errUnavailable || got != nil {
				t.Fatal("accepted invalid threads")
			}
		})
	}
}
