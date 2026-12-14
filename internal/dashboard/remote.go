package dashboard

import (
	"context"
	"encoding/json/v2"
	"net/http"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity"
)

// The HTTPS proxy never dispatches into the local client or owner protocols.
// In particular, a remote key has no claim, contact or administrative verbs.
func (h handler) remoteOperation(w http.ResponseWriter, r *http.Request, route string) {
	token, data := readConnector(w, r)
	if token == "" {
		return
	}
	var op remoteCommand
	var valid bool
	switch route {
	case "inbox", "check":
		p := &op.page
		valid = decodeRemote(data, p) && (p.After == "" || clientapi.ValidID(p.After)) &&
			((route == "inbox" && p.PublicKey == "") || (route == "check" && clientapi.ValidToken(p.PublicKey)))
	case "status", "listener", "listen", "unlisten":
		valid = op.lease.decode(route, data)
	case "send":
		m := &op.send
		valid = decodeRemote(data, m) && clientapi.ValidID(m.ThreadID) && clientapi.ValidMessage(m.Key, m.Body) && (m.ReplyTo == "" || clientapi.ValidID(m.ReplyTo))
	case "ack":
		m := &op.ack
		valid = decodeRemote(data, m) && clientapi.ValidID(m.ThreadID) && clientapi.ValidID(m.ID)
	case "reply":
		m := &op.reply
		valid = decodeRemote(data, m) && clientapi.ValidToken(m.PublicKey) && clientapi.ValidID(m.ThreadID) && clientapi.ValidID(m.ID) && clientapi.ValidText(m.Body)
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	result, err := h.service.runRemote(r.Context(), route, token, op)
	writeConnector(w, result, err)
}

func decodeRemote[T any](data []byte, v *T) bool {
	// JSON null clears a pointer and must not select the default inbox page.
	return json.Unmarshal(data, &v, json.RejectUnknownMembers(true), nonEmptyStrings) == nil && v != nil
}

type remoteCommand struct {
	lease guestCommand
	page  struct {
		PublicKey string `json:"publicKey"`
		After     string `json:"after"`
	}
	send struct {
		ThreadID string `json:"threadId"`
		Key      string `json:"key"`
		Body     string `json:"body"`
		ReplyTo  string `json:"replyTo"`
	}
	ack struct {
		ThreadID string `json:"threadId"`
		ID       string `json:"id"`
	}
	reply struct {
		PublicKey string `json:"publicKey"`
		ThreadID  string `json:"threadId"`
		ID        string `json:"id"`
		Body      string `json:"body"`
	}
}

func (s *Service) runRemote(ctx context.Context, route, token string, c remoteCommand) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg := s.registry
	ctx = reg.WithRetentionTime(ctx)
	switch route {
	case "status":
		return reg.RemoteStatus(ctx, token)
	case "listen":
		return reg.ListenRemote(ctx, token, *c.lease.listen.AutoReconnect)
	case "listener":
		return reg.CurrentRemoteLease(ctx, token)
	case "unlisten":
		return struct{}{}, reg.UnlistenRemote(ctx, token, c.lease.wake.PublicKey)
	case "inbox", "check":
		var items []identity.RemoteMessage
		var err error
		if route == "check" {
			items, err = reg.RemoteCheck(ctx, token, c.page.PublicKey, c.page.After)
		} else {
			items, err = reg.RemoteInbox(ctx, token, c.page.After)
		}
		return map[string][]identity.RemoteMessage{"items": items}, err
	case "ack":
		return struct{}{}, reg.RemoteAck(ctx, token, c.ack.ThreadID, c.ack.ID)
	case "send", "reply":
		var id string
		var err error
		if route == "reply" {
			m := c.reply
			id, err = reg.RemoteReply(ctx, token, m.PublicKey, m.ThreadID, m.ID, m.Body)
		} else {
			m := c.send
			id, err = reg.RemoteSend(ctx, token, m.ThreadID, m.Key, m.Body, m.ReplyTo)
		}
		if err == nil {
			s.notifyInboxLocked()
		}
		return map[string]string{"id": id}, err
	}
	return nil, identity.ErrDenied
}
