package identity

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
	"agent-messenger/internal/sharing"
)

// DirectMessage contains only the content and metadata visible to a participant.
type DirectMessage struct {
	Attachment                        string `json:"attachment,omitempty"`
	ID, SenderID, Body, ReplyTo, Type string
	At                                time.Time
}

func directMessage(row dbgen.TypedDirectMessage) DirectMessage {
	return DirectMessage{
		Type: row.MessageType, ID: row.ID, SenderID: row.SenderID, Body: row.Body, ReplyTo: row.ReplyTo, Attachment: row.Attachment,
		At: time.Unix(0, row.AtNs).UTC(),
	}
}

// authorizedSender orients the active pair with the sender first.
func authorizedSender(ctx context.Context, q *dbgen.Queries, token, threadID string) (participants, error) {
	agent, err := q.ActiveAgent(ctx, dbgen.ActiveAgentParams{TokenDigest: tokenDigest(token), Scope: "send"})
	if err != nil {
		return participants{}, requiredRow(err)
	}
	return activeParticipants(ctx, q, agent.ID, threadID)
}

func activeParticipants(ctx context.Context, q *dbgen.Queries, agentID, threadID string) (participants, error) {
	pair, err := q.OpenPairByID(ctx, threadID)
	if err != nil {
		return participants{}, requiredRow(err)
	}
	if pair.State != "active" {
		return participants{}, ErrDenied
	}
	from, to := pair.InitiatorID, pair.RecipientID
	if agentID == to {
		from, to = to, from
	}
	if agentID != from {
		return participants{}, ErrDenied
	}
	p, err := lookupParticipants(ctx, q, from, to)
	if err != nil {
		return participants{}, err
	}
	if !p.active() {
		return participants{}, ErrDenied
	}
	return p, nil
}

// SendDirect appends one message or returns an identical authorized retry.
func (r *Registry) SendDirect(ctx context.Context, sendKey, threadID, key, body, replyTo string) (string, error) {
	return r.SendTypedDirect(ctx, sendKey, threadID, key, body, replyTo, "message")
}

// SendTypedDirect labels untrusted text. Workflow types cannot be supplied here.
func (r *Registry) SendTypedDirect(ctx context.Context, sendKey, threadID, key, body, replyTo, kind string) (string, error) {
	if !clientapi.ValidTextType(kind) || !clientapi.ValidMessage(key, body) {
		return "", ErrDenied
	}
	return r.deliver(ctx, sendKey, threadID, key, body, replyTo, kind, nil)
}

// All deliveries share the sender's key namespace and transaction.
func (r *Registry) deliver(ctx context.Context, sendKey, threadID, key, body, replyTo, kind string, upload *sharing.Upload) (string, error) {
	var id, attachment string
	if upload != nil {
		attachment = upload.Kind
	}
	err := r.write(ctx, func(q *dbgen.Queries) error {
		p, err := authorizedSender(ctx, q, sendKey, threadID)
		if err != nil {
			return err
		}
		if (upload != nil || kind != "message") && !p.terminals() {
			return ErrDenied
		}
		if err := checkMessageType(ctx, q, threadID, kind); err != nil {
			return err
		}
		previous, err := directRetry(ctx, q, p.from.ID, key)
		if err == nil {
			if previous.FirstNote || previous.Kind != kind || previous.Attachment != attachment || previous.ThreadID != threadID || previous.Body != body || previous.ReplyTo != replyTo {
				return ErrDenied
			}
			id = previous.ID
			if upload != nil {
				return (shareScope{threadID: threadID}).checkRetry(ctx, q, id, upload.Name, upload.Files)
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		if replyTo != "" {
			if _, err := q.DirectReplyTarget(ctx, dbgen.DirectReplyTargetParams{ThreadID: threadID, ID: replyTo}); err != nil {
				return requiredRow(err)
			}
		}
		id = newID()
		if err := q.CreateDirectMessage(ctx, dbgen.CreateDirectMessageParams{
			ID: id, ThreadID: threadID, SenderID: p.from.ID, RequestKey: key, Kind: kind, Body: body, ReplyTo: replyTo, Attachment: attachment, AtNs: r.now().UnixNano(),
		}); err != nil {
			return err
		}
		if upload != nil {
			if err := (shareScope{threadID: threadID}).save(ctx, q, id, upload.Kind, upload.Name, upload.Files); err != nil {
				return err
			}
			return r.pairEvents(ctx, q, p, "share_sent", "share_received")
		}
		return r.pairEvents(ctx, q, p, "message_sent", "message_received")
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Every sender operation checks this shared namespace inside its transaction.
// Closed conversations and removed files still reserve their request keys.
func senderRetry(ctx context.Context, q *dbgen.Queries, sender, key, kind string) (string, error) {
	previous, err := q.SenderRequest(ctx, dbgen.SenderRequestParams{SenderID: sender, RequestKey: key})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if previous.Kind != kind {
		return "", ErrDenied
	}
	return previous.ID, nil
}

func directRetry(ctx context.Context, q *dbgen.Queries, sender, key string) (dbgen.DirectMessage, error) {
	id, err := senderRetry(ctx, q, sender, key, "direct")
	if err != nil {
		return dbgen.DirectMessage{}, err
	}
	if id == "" {
		return dbgen.DirectMessage{}, sql.ErrNoRows
	}
	return q.DirectByID(ctx, id)
}
