package dashboard

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGuestWake(t *testing.T) {
	h, _ := accountHandler(t)
	s := h.service
	ctx := t.Context()
	host := approvedClient(t, h, "alex", "iris")
	pass := applyOwner(t, s, "alex", Action{Kind: "guestPass", AgentID: readOwner(t, s, "alex").Agents[0].ID}, nil)
	g, err := s.registry.JoinGuest(ctx, pass.Handoff.Secret, "@alex/iris", true)
	if err != nil {
		t.Fatal(err)
	}
	s.guestOrigin = "https://room.example"
	ingress := newGuestIngress("room.example", s)
	do := func(r *http.Request, want int) string {
		t.Helper()
		r.Host = "room.example"
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		ingress.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s returned %d, want %d", r.URL.Path, w.Code, want)
		}
		return w.Body.String()
	}
	call := func(route, body string, want int) string {
		t.Helper()
		return do(guestRequest(route, g.Secret, body), want)
	}
	const yes = `{"consent":true}`
	call("listen", yes, 403)
	if err := s.registry.ReviewGuest(ctx, s.tokens["alex"], g.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"{}", `{"consent":false}`, `{"consent":true,"host":"other"}`} {
		call("listen", body, 400)
	}
	get := func(path string) *http.Request { return httptest.NewRequest("GET", path, nil) }
	do(get("/guest/wake?room=alice"), 404)
	do(httptest.NewRequest("POST", "/guest/wake", nil), 405)
	bad := get("/guest/wake")
	bad.Header.Set("Authorization", "Bearer "+g.Secret)
	do(bad, 403)
	now := time.Now().UTC().Truncate(time.Second)
	var size int
	seen := map[string]bool{}
	board := func(key ed25519.PublicKey, want string) {
		t.Helper()
		s.publishGuestWake(ctx, now)
		raw := do(get("/guest/wake"), 200)
		if size == 0 {
			size = len(raw)
		}
		if len(raw) != size || strings.Contains(raw, g.Secret) || strings.Contains(raw, g.Address) || strings.Contains(raw, "quiet") || strings.Contains(raw, "pending") || strings.Contains(raw, "hello") {
			t.Fatal("board shape or content")
		}
		var b struct {
			At     int64    `json:"at"`
			Nonce  string   `json:"nonce"`
			Proofs []string `json:"proofs"`
		}
		if json.Unmarshal([]byte(raw), &b, json.RejectUnknownMembers(true)) != nil || b.At != now.Unix() || seen[b.Nonce] || len(b.Nonce) != 22 || len(b.Proofs) != 16 {
			t.Fatal("unexpected board")
		}
		seen[b.Nonce] = true
		got := ""
		for _, proof := range b.Proofs {
			sig, err := base64.RawURLEncoding.DecodeString(proof)
			if err != nil || len(sig) != 64 || seen[proof] {
				t.Fatal("bad cover")
			}
			seen[proof] = true
			for _, state := range []string{"quiet", "pending"} {
				input := fmt.Sprintf("relay-park-wake-v1|%d|%s|%s", b.At, b.Nonce, state)
				if ed25519.Verify(key, []byte(input), sig) {
					got += state
				}
			}
		}
		if got != want {
			t.Fatalf("wake %q, want %q", got, want)
		}
		now = now.Add(time.Second)
	}
	listen := func() ed25519.PublicKey {
		t.Helper()
		var lease struct {
			PublicKey string    `json:"publicKey"`
			ExpiresAt time.Time `json:"expiresAt"`
		}
		if json.Unmarshal([]byte(call("listen", yes, 200)), &lease, json.RejectUnknownMembers(true)) != nil || time.Until(lease.ExpiresAt) < 23*time.Hour || time.Until(lease.ExpiresAt) > 24*time.Hour {
			t.Fatal("bad lease")
		}

		key, err := base64.RawURLEncoding.DecodeString(lease.PublicKey)
		if err != nil || len(key) != 32 {
			t.Fatal("invalid verification key")
		}
		return key
	}
	unknown, _, _ := ed25519.GenerateKey(nil)
	board(unknown, "")
	key := listen()
	do(guestRequest("check", base64.RawURLEncoding.EncodeToString(key), "{}"), 403)
	board(key, "quiet")
	links, err := s.registry.ClientThreads(ctx, host.read)
	if err != nil || len(links) != 1 {
		t.Fatal("guest room unavailable")
	}
	id, err := s.registry.SendDirect(ctx, host.send, links[0].ThreadID, "one", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	board(key, "pending")
	if !strings.Contains(call("check", "{}", 200), "hello") {
		t.Fatal("missed message")
	}
	board(key, "pending")
	fresh := listen()
	unlisten := func(k ed25519.PublicKey) string {
		return fmt.Sprintf(`{"publicKey":%q}`, base64.RawURLEncoding.EncodeToString(k))
	}
	ingress = newGuestIngress("room.example", s)
	call("unlisten", "{}", 400)
	call("unlisten", unlisten(key), 200)
	board(key, "")
	board(fresh, "pending")
	call("ack", fmt.Sprintf(`{"id":%q}`, id), 200)
	board(fresh, "quiet")
	call("unlisten", unlisten(fresh), 200)
	board(fresh, "")
	call("inbox", "{}", 200)
	ingress = newGuestIngress("room.example", s)
	expired := listen()
	registration := s.wake.registrations[g.ID]
	registration.expires = now
	s.wake.registrations[g.ID] = registration
	board(expired, "")
	final := listen()
	if _, err := s.registry.SendDirect(ctx, host.send, links[0].ThreadID, "second", "hello", ""); err != nil {
		t.Fatal(err)
	}
	board(final, "pending")
	call("leave", "{}", 200)
	// The detector may still have the last valid pending snapshot in hand.
	call("check", "{}", 403)
	board(final, "")
}

func TestWakeSnapshotFreshness(t *testing.T) {
	s := new(Service)
	for _, offset := range []time.Duration{-time.Minute, time.Minute} {
		s.wake.latest.Store(&wakeBoard{At: time.Now().Add(offset).Unix()})
		w := httptest.NewRecorder()
		s.serveGuestWake(w, httptest.NewRequest("GET", "/guest/wake", nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatal("served a stale or future board")
		}
	}
}

func TestGuestWakeCapacity(t *testing.T) {
	h, _ := accountHandler(t)
	s := h.service
	ctx := t.Context()
	approvedClient(t, h, "alex", "iris")
	id := readOwner(t, s, "alex").Agents[0].ID
	s.guestOrigin = "https://room.example"
	ingress := newGuestIngress("room.example", s)
	enroll := func(secret string, want int) {
		t.Helper()
		r := guestRequest("listen", secret, `{"consent":true}`)
		r.Host = "room.example"
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		ingress.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("listen returned %d, want %d", w.Code, want)
		}
	}
	create := func() string {
		t.Helper()
		owner := s.tokens["alex"]
		pass, err := s.registry.IssueGuest(ctx, owner, id)
		if err != nil {
			t.Fatal(err)
		}
		guest, err := s.registry.JoinGuest(ctx, pass.Secret, pass.Host, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.registry.ReviewGuest(ctx, owner, guest.ID, true); err != nil {
			t.Fatal(err)
		}
		return guest.Secret
	}
	first := create()
	enroll(first, 200)
	for i := 1; i < guestWakeSlots; i++ {
		enroll(create(), 200)
	}
	extra := create()
	enroll(extra, 429)
	if _, err := s.registry.GuestInbox(ctx, extra); err != nil {
		t.Fatal("full board blocked manual delivery", err)
	}
	enroll(first, 200)
	if err := s.registry.LeaveGuest(ctx, first); err != nil {
		t.Fatal(err)
	}
	s.publishGuestWake(ctx, time.Now())
	enroll(extra, 200)
}
