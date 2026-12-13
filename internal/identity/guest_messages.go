package identity

import (
	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
	"context"
	"crypto/ed25519"
	"time"
)

type GuestMessage struct {
	ID      string    `json:"id"`
	Body    string    `json:"body"`
	ReplyTo string    `json:"replyTo,omitempty"`
	At      time.Time `json:"at"`
}

func (r *Registry) GuestSend(ctx context.Context, secret, key, body, replyTo string) (string, error) {
	if !clientapi.ValidMessage(key, body) || (replyTo != "" && !clientapi.ValidID(replyTo)) {
		return "", ErrDenied
	}
	return r.deliver(ctx, deliveryTarget{guestKey: secret}, key, body, replyTo, "message", nil)
}

// The guest's entire readable surface is one page of unacknowledged text
// addressed to this pass. Acknowledging a message makes room for the next.
func (r *Registry) GuestInbox(ctx context.Context, key string) ([]GuestMessage, error) {
	return r.guestInbox(ctx, key, nil)
}

// GuestCheck requires a live enrollment even if a previously published
// board still signals pending text. An empty public key cannot opt out.
func (r *Registry) GuestCheck(ctx context.Context, key, publicKey string) ([]GuestMessage, error) {
	return r.guestInbox(ctx, key, &publicKey)
}

func (r *Registry) guestInbox(ctx context.Context, key string, publicKey *string) ([]GuestMessage, error) {
	var items []GuestMessage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		var params dbgen.GuestIncomingParams
		if publicKey == nil {
			g, pair, err := guestRoom(ctx, q, key, r.now().UnixNano())
			if err != nil {
				return err
			}
			params = dbgen.GuestIncomingParams{ThreadID: pair.ID, SenderID: g.HostID, ClientID: g.AgentID}
		} else {
			row, err := q.GuestEnrollment(ctx, tokenDigest(key))
			if err != nil {
				return requiredRow(err)
			}
			if guestPublicKey(ed25519.NewKeyFromSeed(row.Seed)) != *publicKey {
				return ErrDenied
			}
			params = dbgen.GuestIncomingParams{ThreadID: row.ThreadID, SenderID: row.HostID, ClientID: row.AgentID}
		}
		rows, err := q.GuestIncoming(ctx, params)
		if err != nil {
			return err
		}
		items = make([]GuestMessage, 0, len(rows))
		for _, m := range rows {
			items = append(items, GuestMessage{ID: m.ID, Body: m.Body, ReplyTo: m.ReplyTo, At: time.Unix(0, m.AtNs).UTC()})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Registry) GuestAck(ctx context.Context, key, id string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		g, pair, err := guestRoom(ctx, q, key, r.now().UnixNano())
		if err != nil {
			return err
		}
		row, err := incomingTarget(ctx, q, g.AgentID, "all", id)
		if err != nil {
			return err
		}
		if row.ThreadID != pair.ID {
			return ErrDenied
		}
		return q.AcknowledgeClientMessage(ctx, dbgen.AcknowledgeClientMessageParams{ClientID: g.AgentID, MessageID: id})
	})
}
