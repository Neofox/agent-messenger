package dashboard

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"sync/atomic"
	"time"

	"agent-messenger/internal/identity"
)

// A detector has no vault access. It knows a verification key, never the
// guest bearer. Anonymous readers all get the same constant-size snapshot.
const guestWakeSlots = identity.GuestWakeSlots

type guestWake struct {
	// The guest GET never touches private storage. All clients see the same
	// last signed snapshot, including on the first tick after a restart.
	latest atomic.Pointer[wakeBoard]
}

type wakeBoard struct {
	At     int64                  `json:"at"`
	Nonce  string                 `json:"nonce"`
	Proofs [guestWakeSlots]string `json:"proofs"`
}

func (s *Service) maintainGuestWake(ctx context.Context) {
	ticks := time.NewTicker(5 * time.Second)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			s.publishGuestWake(ctx, time.Now())
		}
	}
}

func (s *Service) publishGuestWake(ctx context.Context, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	proofs, err := s.registry.GuestProofs(ctx, now)
	if err != nil || len(proofs) > guestWakeSlots {
		// An unavailable registry must look like a transient outage to hooks.
		// An empty but valid board would suggest their enrollment was removed.
		s.wake.latest.Store(nil)
		return
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	b := wakeBoard{At: now.Unix(), Nonce: base64.RawURLEncoding.EncodeToString(nonce[:])}
	prefix := fmt.Sprintf("relay-park-wake-v2|%d|%s|", b.At, b.Nonce)
	for i := range b.Proofs {
		var signer ed25519.PrivateKey
		state, mode, end := identity.GuestQuiet, "once", now.Add(24*time.Hour).Unix()
		if i < len(proofs) {
			proof := proofs[i]
			signer, state, end = proof.Signer, proof.State, proof.Lease.ExpiresAt.Unix()
			if proof.Lease.AutoReconnect {
				mode = "auto"
			}
		}
		// Use real, distinct signatures for padding too. Random bytes would
		// be distinguishable from Ed25519 signatures by their encoding.
		if signer == nil {
			_, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				return
			}
			signer = key
		}
		payload := fmt.Sprintf("%s%s|%s|%d", prefix, state, mode, end)
		b.Proofs[i] = base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, []byte(payload)))
	}
	// A key holder can identify their own proof. Mix in the cover slots
	// so its position does not reveal the number of other listeners.
	for i := len(b.Proofs) - 1; i > 0; i-- {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return
		}
		j := int(index.Int64())
		b.Proofs[i], b.Proofs[j] = b.Proofs[j], b.Proofs[i]
	}
	s.wake.latest.Store(&b)
}

func (s *Service) serveGuestWake(w http.ResponseWriter, r *http.Request) {
	if r.RequestURI != "/guest/wake" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !requireMethod(w, r, "GET") {
		return
	}
	if r.ContentLength != 0 || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	board := s.wake.latest.Load()
	if board == nil || time.Since(time.Unix(board.At, 0)).Abs() > 30*time.Second {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, board)
}
