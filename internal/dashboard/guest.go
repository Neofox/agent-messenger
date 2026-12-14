package dashboard

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity"
)

// The guest protocol intentionally has no arbitrary address, room selector,
// grant, action or directory lookup. Even reads require a non-browser POST.
func (h handler) guest(w http.ResponseWriter, r *http.Request) {
	if connectorRequest(w, r) {
		h.guestOperation(w, r, strings.TrimPrefix(r.URL.Path, "/api/guest/"))
	}
}

func connectorRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.RequestURI != r.URL.Path {
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	if !requireMethod(w, r, "POST") {
		return false
	}
	if !clientHeaders(r) {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	return true
}

func readConnector(w http.ResponseWriter, r *http.Request) (string, []byte) {
	auth := r.Header.Values("Authorization")
	if len(auth) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return "", nil
	}
	token, ok := strings.CutPrefix(auth[0], "Bearer ")
	if !ok || !clientapi.ValidToken(token) {
		w.WriteHeader(http.StatusUnauthorized)
		return "", nil
	}
	data, status := readJSON(w, r, 4<<10)
	if status != 0 || len(r.Trailer) != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return "", nil
	}
	return token, data
}

// Only the guest transport and the browser consent form can select join.
func (h handler) guestOperation(w http.ResponseWriter, r *http.Request, route string) {
	token, data := readConnector(w, r)
	if token == "" {
		return
	}
	var op guestCommand
	switch route {
	case "listen", "unlisten", "listener", "check":
		if h.service.guestOrigin == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	case "join", "redeem", "status", "transfer", "leave", "send", "inbox", "ack":
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !op.decode(route, data) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	result, err := h.service.runGuest(r.Context(), route, token, op)
	writeConnector(w, result, err)
}

func writeConnector(w http.ResponseWriter, result any, err error) {
	switch {
	case errors.Is(err, identity.ErrDenied):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, identity.ErrWakeCapacity):
		w.WriteHeader(http.StatusTooManyRequests)
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
	default:
		writeJSON(w, result)
	}
}

type guestCommand struct {
	pair struct {
		Host      string `json:"host"`
		Consent   bool   `json:"consent"`
		KeyDigest string `json:"keyDigest"`
	}
	listen struct {
		Consent       bool  `json:"consent"`
		AutoReconnect *bool `json:"autoReconnect"`
	}
	wake struct {
		PublicKey string `json:"publicKey"`
	}
	optIn struct {
		Consent bool `json:"consent"`
	}
	send struct {
		Key     string `json:"key"`
		Body    string `json:"body"`
		ReplyTo string `json:"replyTo"`
	}
	ack struct {
		ID string `json:"id"`
	}
}

func (c *guestCommand) decode(route string, data []byte) bool {
	parse := func(dst any) bool {
		return json.Unmarshal(data, dst, json.RejectUnknownMembers(true), nonEmptyStrings) == nil
	}
	switch route {
	case "join", "redeem":
		return parse(&c.pair) && c.pair.Consent && clientapi.ValidAddress(c.pair.Host) &&
			(route == "join" && c.pair.KeyDigest == "" || route == "redeem" && clientapi.ValidToken(c.pair.KeyDigest))
	case "listen":
		return parse(&c.listen) && c.listen.Consent && c.listen.AutoReconnect != nil
	case "transfer":
		return parse(&c.optIn) && c.optIn.Consent
	case "send":
		return parse(&c.send) && clientapi.ValidMessage(c.send.Key, c.send.Body) && (c.send.ReplyTo == "" || clientapi.ValidID(c.send.ReplyTo))
	case "ack":
		return parse(&c.ack) && clientapi.ValidID(c.ack.ID)
	case "unlisten", "check":
		return parse(&c.wake) && clientapi.ValidToken(c.wake.PublicKey)
	case "status", "leave", "inbox", "listener":
		var empty *struct{}
		return parse(&empty) && empty != nil
	}
	return false
}

func (s *Service) runGuest(ctx context.Context, route, token string, c guestCommand) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg := s.registry
	ctx = reg.WithRetentionTime(ctx)
	switch route {
	case "join":
		guest, err := reg.JoinGuest(ctx, token, c.pair.Host, c.pair.Consent)
		if err == nil {
			s.notifyInboxLocked()
		}
		return guest, err
	case "redeem":
		return reg.RedeemGuest(ctx, token, c.pair.Host, c.pair.Consent, c.pair.KeyDigest)
	case "transfer":
		ticket, err := reg.GuestTransfer(ctx, token, c.optIn.Consent)
		return map[string]string{"ticket": ticket}, err
	case "status":
		return reg.GuestStatus(ctx, token)
	case "leave":
		err := reg.LeaveGuest(ctx, token)
		if err == nil {
			s.notifyInboxLocked()
		}
		return struct{}{}, err
	case "send":
		id, err := reg.GuestSend(ctx, token, c.send.Key, c.send.Body, c.send.ReplyTo)
		if err == nil {
			s.notifyInboxLocked()
		}
		return map[string]string{"id": id}, err
	case "listen":
		return reg.ListenGuest(ctx, token, *c.listen.AutoReconnect)
	case "listener":
		return reg.CurrentGuestLease(ctx, token)
	case "unlisten":
		return struct{}{}, reg.UnlistenGuest(ctx, token, c.wake.PublicKey)
	case "check":
		items, err := reg.GuestCheck(ctx, token, c.wake.PublicKey)
		return map[string][]identity.GuestMessage{"items": items}, err
	case "inbox":
		items, err := reg.GuestInbox(ctx, token)
		return map[string][]identity.GuestMessage{"items": items}, err
	case "ack":
		return struct{}{}, reg.GuestAck(ctx, token, c.ack.ID)
	}
	return nil, identity.ErrDenied
}
