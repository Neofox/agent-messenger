//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
)

const (
	sessionPass = "synthetic test phrase\n"
	threadID    = "-AAAAAAAAAAAAAAAAAAAAA"
	messageID   = "--AAAAAAAAAAAAAAAAAAAA"
	targetJSON  = `{"threadId":"` + threadID + `","id":"` + messageID + `"}`
	sendJSON    = `{"threadId":"` + threadID + `","key":"-retry","body":"test"}`
)

func passPipe(t *testing.T, input string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal("creating pipe")
	}
	t.Cleanup(func() { r.Close() })
	if _, err = w.WriteString(input); err != nil || w.Close() != nil {
		t.Fatal("writing pipe")
	}
	return r
}

// Keep actual age encryption but use a low work factor for repeated test unlocks.
func sessionProfile(t *testing.T, address string, port int) (string, profile) {
	t.Helper()
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("profile permissions")
	}
	path := filepath.Join(dir, "profile.age")
	p, err := newProfile(address, port)
	if err != nil {
		t.Fatal("creating profile")
	}
	recipient, err := age.NewScryptRecipient(strings.TrimSuffix(sessionPass, "\n"))
	if err != nil {
		t.Fatal("creating recipient")
	}
	recipient.SetWorkFactor(10)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal("creating fixture")
	}
	w, err := age.Encrypt(f, recipient)
	if err != nil || json.MarshalWrite(w, p) != nil || w.Close() != nil || f.Close() != nil {
		t.Fatal("encrypting fixture")
	}
	return path, p
}

func TestSessionUnlock(t *testing.T) {
	var requests atomic.Int32
	var p profile
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/api/client/identity":
			json.MarshalWrite(w, p.identity)
		case "/api/client/threads":
			io.WriteString(w, `{"items":[]}`)
		default:
			t.Error("unexpected route")
		}
	}))
	port := server.Listener.Addr().(*net.TCPAddr).Port
	file, p := sessionProfile(t, "@alex/muse", port)
	server.Start()
	defer server.Close()
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal("reading fixture")
	}
	regular, err := os.CreateTemp(t.TempDir(), "pass")
	if err != nil {
		t.Fatal("regular fixture")
	}
	defer regular.Close()
	if _, err := regular.WriteString(sessionPass); err != nil {
		t.Fatal("writing regular fixture")
	}
	if _, err := regular.Seek(0, io.SeekStart); err != nil {
		t.Fatal("rewinding regular fixture")
	}
	for _, in := range []*os.File{nil, os.Stdin, os.Stdout, os.Stderr, regular, passPipe(t, "different private phrase\n"), passPipe(t, sessionPass+"extra\n"), passPipe(t, strings.Repeat("ab", 1025))} {
		if got, err := OpenSession(file, p.Address, port, in); err == nil || got != nil {
			t.Fatal("accepted invalid unlock input")
		}
	}
	if offset, err := regular.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
		t.Fatal("regular file must be rejected without reading")
	}
	for _, bad := range []struct {
		path, addr string
		port       int
	}{
		{file, p.Address, port + 1}, {file, "@sam/muse", port}, {file + "-missing", p.Address, port},
	} {
		if got, err := OpenSession(bad.path, bad.addr, bad.port, passPipe(t, sessionPass)); err == nil || got != nil {
			t.Fatal("loaded unbound profile")
		}
	}
	for _, bad := range []struct {
		addr string
		port int
	}{{"@other/muse", port}, {p.Address, 80}, {p.Address, 0}, {p.Address, 65536}} {
		path, _ := sessionProfile(t, bad.addr, bad.port)
		if got, err := OpenSession(path, bad.addr, bad.port, passPipe(t, sessionPass)); err == nil || got != nil {
			t.Fatal("loaded invalid profile")
		}
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal("socket fixture")
	}
	in, out := os.NewFile(uintptr(pair[0]), "read"), os.NewFile(uintptr(pair[1]), "write")
	defer in.Close()
	if _, err := out.WriteString(sessionPass); err != nil || out.Close() != nil {
		t.Fatal("writing socket")
	}
	session, err := OpenSession(file, p.Address, port, in)
	if err != nil || requests.Load() != 0 {
		t.Fatal("unlock failed or made network request")
	}
	if _, err := in.Stat(); err != nil {
		t.Fatal("closed caller-owned descriptor")
	}
	if Run([]string{"-profile", file, "-port", strconv.Itoa(port), "threads"}, passPipe(t, sessionPass), io.Discard, io.Discard) != 0 || requests.Load() != 2 {
		t.Fatal("CLI blocked from same directory")
	}
	if _, err := session.Call(t.Context(), "threads", nil); err != nil || requests.Load() != 4 {
		t.Fatal("session unusable after CLI access")
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("modified profile")
	}
}

func TestSessionDirectoryLock(t *testing.T) {
	path, p := sessionProfile(t, "@alex/nova", 7373)
	reader, err := openStoreWithLock(path, syscall.LOCK_SH)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(path, p.Address, p.Port, passPipe(t, sessionPass)); err != nil {
		reader.Close()
		t.Fatal("another reader blocked session unlock")
	}
	other := filepath.Join(filepath.Dir(path), "another.age")
	writer, err := openStore(other)
	reader.Close()
	if err == nil {
		writer.Close()
		t.Fatal("CLI opened a directory held by a reader")
	}
	writer, err = openStore(other)
	if err != nil {
		t.Fatal("session retained the directory lock")
	}
	defer writer.Close()
	if _, err := OpenSession(path, p.Address, p.Port, passPipe(t, sessionPass)); err == nil {
		t.Fatal("session opened during exclusive CLI access")
	}
}

func openTestSession(t *testing.T, handler func(http.ResponseWriter, *http.Request, profile)) *Session {
	t.Helper()
	var p profile
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		handler(w, r, p)
	}))
	port := server.Listener.Addr().(*net.TCPAddr).Port
	path, p := sessionProfile(t, "@alex/nova", port)
	server.Start()
	t.Cleanup(server.Close)
	session, err := OpenSession(path, p.Address, port, passPipe(t, sessionPass))
	if err != nil {
		t.Fatal("unlock session")
	}
	if os.Remove(path) != nil {
		t.Fatal("removing profile")
	}
	return session
}

func TestSessionRejectsArgumentsBeforeContact(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	for i, tc := range []struct{ name, args string }{
		{"install", "{}"}, {"claim", "{}"}, {"identity", `{"scope":"listen"}`}, {"identity", `{"scope":"READ"}`}, {"identity", `{"Scope":"read"}`},
		{"identity", `{"scope":"send","scope":"read"}`}, {"identity", `{"scope":"read","\u0073cope":"read"}`},
		{"threads", "null"}, {"inbox", "[]"}, {"inbox", " "}, {"threads", `{"key":null}`}, {"inbox", "{}{}"}, {"Inbox", "{}"},
		{"inbox", `{"after":null}`}, {"inbox", `{"after":""}`}, {"inbox", `{"after":1}`},
		{"inbox", `{"after":"` + messageID[:21] + `B"}`}, {"inbox", `{"after":"` + messageID + `="}`},
		{"inbox", `{"After":"` + messageID + `"}`}, {"inbox", `{"offset":"0"}`},
		{"inbox", `{"after":"` + messageID + `","limit":"1"}`}, {"inbox", `{"after":"` + messageID + `","after":"` + threadID + `"}`},
		{"read", ""}, {"read", `{"threadId":"` + threadID + `"}`}, {"ack", strings.Replace(targetJSON, "threadId", "threadID", 1)},
		{"ack", strings.Replace(targetJSON, messageID, messageID[:21]+"B", 1)},
		{"start", `{"peer":"@sam/Muse","key":"one","body":"test"}`}, {"start", `{"peer":"@alex/nova","key":"one","body":"test"}`},
		{"send", strings.Replace(sendJSON, "-retry", strings.Repeat("x", 65), 1)},
		{"send", strings.Replace(sendJSON, "test", strings.Repeat("가", 171), 1)},
		{"send", strings.Replace(sendJSON, "test", " ", 1)},
		{"send", strings.Replace(sendJSON, `"test"`, "null", 1)},
		{"send", strings.Replace(sendJSON, "test", "\xff", 1)},
		{"send", sendJSON[:len(sendJSON)-1] + `,"replyTo":""}`},
		{"send", sendJSON[:len(sendJSON)-1] + `,"replyTo":null}`},
		{"send", sendJSON[:len(sendJSON)-1] + `,"replyTo":3}`},
		{"send", sendJSON[:len(sendJSON)-1] + `,"port":"1234"}`},
	} {
		if got, err := s.Call(t.Context(), tc.name, []byte(tc.args)); got != nil || err != errInput {
			t.Errorf("case %d accepted or returned uncontrolled error", i)
		}
	}
}

func TestSessionOperations(t *testing.T) {
	const linkJSON = `{"threadId":"` + threadID + `","peer":"@sam/muse","state":"pending"}`
	const fields = `"threadId":"` + threadID + `","id":"` + messageID + `","from":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":""`
	const sendResult = `{"id":"` + messageID + `"}`
	for _, tc := range []struct{ name, scope, args, result string }{
		{"identity", "read", `{"scope":"read"}`, ""},
		{"identity", "send", `{"scope":"send"}`, ""},
		{"start", "send", `{"peer":"@sam/muse","key":"first","body":"hello"}`, linkJSON},
		{"threads", "read", "", `{"items":[` + linkJSON + `]}`},
		{"inbox", "read", "{}", `{"items":[{` + fields + `}],"remaining":0}`},
		{"inbox", "read", `{"after":"` + messageID + `"}`, `{"items":[],"remaining":0}`},
		{"read", "read", targetJSON, `{` + fields + `,"body":"private fixture"}`},
		{"ack", "read", targetJSON, targetJSON},
		{"send", "send", sendJSON, sendResult},
		{"send", "send", sendJSON[:len(sendJSON)-1] + `,"replyTo":"` + messageID + `"}`, sendResult},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			var wantID atomic.Value
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				if r.Header.Get("Authorization") != "Bearer "+p.Keys[tc.scope] {
					t.Error("wrong grant")
				}
				route, args, result := tc.name, tc.args, tc.result
				if count.Add(1) == 1 {
					route, args = "identity", `{"scope":"`+tc.scope+`"}`
					result = `{"id":"` + p.ID + `","address":"@alex/nova"}`
					wantID.Store(result)
				} else if args == "" {
					args = "{}"
				}
				data, err := io.ReadAll(r.Body)
				if err != nil || r.URL.Path != "/api/client/"+route || !sameJSON(data, jsontext.Value(args)) {
					t.Error("unexpected request")
				}
				io.WriteString(w, result)
			})
			got, err := s.Call(t.Context(), tc.name, []byte(tc.args))
			if err != nil {
				t.Fatal("call failed")
			}
			want, n := tc.result, int32(2)
			if tc.name == "identity" {
				want, n = wantID.Load().(string), 1
			}
			data, err := json.Marshal(got)
			if err != nil || !sameJSON(data, jsontext.Value(want)) || count.Load() != n {
				t.Fatal("wrong result or request count")
			}
		})
	}
}

func TestInboxCount(t *testing.T) {
	const first = `{"threadId":"` + threadID + `","id":"` + messageID + `","from":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":""}`
	const reply = `{"threadId":"` + threadID + `","id":"AAAAAAAAAAAAAAAAAAAAAA","from":"@sam/nova","at":"2026-12-13T00:01:00Z","replyTo":"` + messageID + `"}`
	items := make([]string, 25)
	for i := range items {
		items[i] = strings.Replace(first, messageID, fmt.Sprintf("%021dA", i), 1)
	}
	full := `{"items":[` + strings.Join(items, ",") + `]`
	more := full + `,"next":"000000000000000000024A","remaining":`
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		want    int
		wantErr error
	}{
		{"empty", 200, `{"items":[],"remaining":0}`, 0, nil},
		{"messages", 200, `{"items":[` + first + `,` + reply + `],"remaining":0}`, 2, nil},
		{"full final page", 200, full + `,"remaining":0}`, 25, nil},
		{"more", 200, more + `36}`, 61, nil},
		{"maximum", 200, more + strconv.Itoa(math.MaxInt-25) + `}`, math.MaxInt, nil},
		{"overflow", 200, more + strconv.Itoa(math.MaxInt-24) + `}`, 0, errUnavailable},
		{"revoked after verification", 403, `{"items":[],"remaining":0}`, 0, errDenied},
		{"unavailable", 503, `{"items":[],"remaining":0}`, 0, errUnavailable},
		{"missing items", 200, `{"remaining":0}`, 0, errUnavailable},
		{"null items", 200, `{"items":null,"remaining":0}`, 0, errUnavailable},
		{"missing remaining", 200, `{"items":[]}`, 0, errUnavailable},
		{"null remaining", 200, `{"items":[],"remaining":null}`, 0, errUnavailable},
		{"negative remaining", 200, `{"items":[],"remaining":-1}`, 0, errUnavailable},
		{"fractional remaining", 200, more + `1.5}`, 0, errUnavailable},
		{"string remaining", 200, more + `"1"}`, 0, errUnavailable},
		{"duplicate field", 200, `{"items":[],"remaining":0,"remaining":0}`, 0, errUnavailable},
		{"empty next", 200, `{"items":[],"remaining":0,"next":""}`, 0, errUnavailable},
		{"null next", 200, `{"items":[],"remaining":0,"next":null}`, 0, errUnavailable},
		{"next on final page", 200, more + `0}`, 0, errUnavailable},
		{"missing next", 200, full + `,"remaining":1}`, 0, errUnavailable},
		{"wrong next", 200, full + `,"remaining":1,"next":"000000000000000000023A"}`, 0, errUnavailable},
		{"short page with next", 200, `{"items":[` + first + `],"remaining":1,"next":"` + messageID + `"}`, 0, errUnavailable},
		{"overfull", 200, `{"items":[` + first + `,` + strings.Join(items, ",") + `],"remaining":0}`, 0, errUnavailable},
		{"duplicate message", 200, `{"items":[` + first + `,` + reply + `,` + first + `],"remaining":0}`, 0, errUnavailable},
		{"noncanonical ID", 200, `{"items":[` + strings.Replace(first, messageID, messageID[:21]+"B", 1) + `],"remaining":0}`, 0, errUnavailable},
		{"invalid second item", 200, `{"items":[` + first + `,{}],"remaining":0}`, 0, errUnavailable},
		{"unexpected body", 200, `{"items":[],"remaining":0,"body":"private"}`, 0, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				data, err := io.ReadAll(r.Body)
				if err != nil || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+p.Keys["read"] {
					t.Error("expected read grant")
				}
				if requests.Add(1) == 1 {
					if r.URL.RequestURI() != "/api/client/identity" || string(data) != `{"scope":"read"}` {
						t.Error("expected read verification")
					}
					json.MarshalWrite(w, p.identity)
					return
				}
				if r.URL.RequestURI() != "/api/client/inbox" || string(data) != "{}" {
					t.Error("expected inbox request")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			s.sendKey = ""
			got, err := s.InboxCount(t.Context())
			if err != tc.wantErr || got != tc.want || requests.Load() != 2 {
				t.Fatalf("count %d, error %v, requests %d", got, err, requests.Load())
			}
		})
	}
}

func TestInboxRejectsEchoedAnchor(t *testing.T) {
	const item = `{"threadId":"` + threadID + `","id":"` + messageID + `","from":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":""}`
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		if r.URL.Path == "/api/client/identity" {
			json.MarshalWrite(w, p.identity)
			return
		}
		other := strings.Replace(item, messageID, "AAAAAAAAAAAAAAAAAAAAAA", 1)
		io.WriteString(w, `{"items":[`+other+`,`+item+`],"remaining":0}`)
	})
	if got, err := s.Call(t.Context(), "inbox", []byte(`{"after":"`+messageID+`"}`)); err != errUnavailable || got != nil {
		t.Fatal("accepted echoed inbox anchor or returned an uncontrolled error")
	}
}

func TestInboxCountRejectsBeforeContact(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.InboxCount(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	s.readKey = ""
	if _, err := s.InboxCount(t.Context()); err != errDenied {
		t.Fatal("accepted missing read grant")
	}
}

func TestInboxCountRequiresReadIdentity(t *testing.T) {
	for _, name := range []string{"revoked", "wrong ID", "wrong address"} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				requests.Add(1)
				if r.URL.Path != "/api/client/identity" {
					t.Error("queried inbox without verified identity")
				}
				switch name {
				case "revoked":
					w.WriteHeader(403)
					return
				case "wrong ID":
					p.ID = "cli_" + strings.Repeat("a", 64)
				case "wrong address":
					p.Address = "@sam/other"
				}
				json.MarshalWrite(w, p.identity)
			})
			if _, err := s.InboxCount(t.Context()); err != errDenied || requests.Load() != 1 {
				t.Fatalf("error %v, requests %d", err, requests.Load())
			}
		})
	}
}

func TestSessionRejectsSubstitutedIdentity(t *testing.T) {
	for _, field := range []string{"id", "address"} {
		t.Run(field, func(t *testing.T) {
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				if r.URL.Path != "/api/client/identity" {
					t.Error("write after failed verification")
				}
				if field == "id" {
					p.ID = "cli_" + strings.Repeat("a", 64)
				} else {
					p.Address = "@sam/other"
				}
				json.MarshalWrite(w, p.identity)
			})
			if got, err := s.Call(t.Context(), "send", []byte(sendJSON)); got != nil || err != errDenied {
				t.Fatal("accepted substituted identity")
			}
		})
	}
}

func TestSessionRechecksGrantsConcurrently(t *testing.T) {
	var denied atomic.Bool
	var writes atomic.Int32
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		switch r.URL.Path {
		case "/api/client/identity":
			if denied.Load() && r.Header.Get("Authorization") == "Bearer "+p.Keys["send"] {
				http.Error(w, "private diagnostics", 403)
				return
			}
			json.MarshalWrite(w, p.identity)
		case "/api/client/send":
			writes.Add(1)
			io.WriteString(w, `{"id":"`+messageID+`"}`)
		case "/api/client/inbox":
			io.WriteString(w, `{"items":[],"remaining":0}`)
		default:
			t.Error("unexpected route")
		}
	})
	if _, err := s.Call(t.Context(), "send", []byte(sendJSON)); err != nil {
		t.Fatal("initial send failed")
	}
	denied.Store(true)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got, err := s.Call(t.Context(), "send", []byte(sendJSON)); got != nil || err != errDenied {
				t.Error("revocation ignored")
			}
			if _, err := s.Call(t.Context(), "inbox", nil); err != nil {
				t.Error("independent grant failed")
			}
		})
	}
	wg.Wait()
	if writes.Load() != 1 {
		t.Fatal("unexpected write")
	}
}

func TestSessionCancellation(t *testing.T) {
	for _, stage := range []string{"identity", "send"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var writes atomic.Int32
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				io.Copy(io.Discard, r.Body)
				if r.URL.Path == "/api/client/send" {
					writes.Add(1)
				}
				if r.URL.Path == "/api/client/"+stage {
					cancel()
					select {
					case <-r.Context().Done():
					case <-time.After(2 * time.Second):
						t.Error("HTTP request not canceled")
					}
				}
				if r.URL.Path == "/api/client/identity" {
					json.MarshalWrite(w, p.identity)
				} else {
					io.WriteString(w, `{"id":"`+messageID+`"}`)
				}
			})
			if got, err := s.Call(ctx, "send", []byte(sendJSON)); got != nil || !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation did not reach caller")
			}
			if stage == "identity" && writes.Load() != 0 {
				t.Fatal("write after cancellation")
			}
		})
	}
}

func sameJSON(a, b jsontext.Value) bool {
	return a.Canonicalize() == nil && b.Canonicalize() == nil && bytes.Equal(a, b)
}
