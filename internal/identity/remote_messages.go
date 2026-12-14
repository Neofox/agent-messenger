package identity

import (
	"context"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

type RemoteStatus struct {
	Address   string         `json:"address"`
	AutoReply bool           `json:"autoReply"`
	Threads   []RemoteThread `json:"threads"`
}

type RemoteThread struct {
	ThreadID string `json:"threadId"`
	Peer     string `json:"peer"`
}

type RemoteMessage struct {
	ID       string    `json:"id"`
	ThreadID string    `json:"threadId"`
	From     string    `json:"from"`
	Body     string    `json:"body"`
	ReplyTo  string    `json:"replyTo,omitempty"`
	At       time.Time `json:"at"`
}

// RemoteStatus exposes only approved contacts, including private guest rooms.
func (r *Registry) RemoteStatus(ctx context.Context, key string) (RemoteStatus, error) {
	var status RemoteStatus
	err := r.write(ctx, func(q *dbgen.Queries) error {
		a, err := q.RemoteByKey(ctx, tokenDigest(key))
		if err != nil {
			return requiredRow(err)
		}
		rows, err := q.ClientThreads(ctx, a.AgentID)
		if err != nil {
			return err
		}
		status = RemoteStatus{Address: a.Address, AutoReply: a.AutoReply != 0, Threads: make([]RemoteThread, 0, len(rows))}
		for _, row := range rows {
			if row.State == "active" {
				status.Threads = append(status.Threads, RemoteThread{ThreadID: row.ID, Peer: address(row.Handle, row.Name)})
			}
		}
		return nil
	})
	if err != nil {
		return RemoteStatus{}, err
	}
	return status, nil
}

func (r *Registry) RemoteSend(ctx context.Context, key, threadID, requestKey, body, replyTo string) (string, error) {
	if !clientapi.ValidToken(key) || !clientapi.ValidID(threadID) || !clientapi.ValidMessage(requestKey, body) || (replyTo != "" && !clientapi.ValidID(replyTo)) {
		return "", ErrDenied
	}
	return r.deliver(ctx, deliveryTarget{remoteKey: key, threadID: threadID}, requestKey, body, replyTo, "message", nil)
}

// RemoteInbox lists pending direct text in commit order, up to 25 messages
// after an optional incoming message ID. Acknowledging a page is independent.
func (r *Registry) RemoteInbox(ctx context.Context, key, after string) ([]RemoteMessage, error) {
	return r.remoteInbox(ctx, key, after, nil)
}

// RemoteCheck rechecks listener consent and each room's automation stops
// even if a previously published board still shows a pending item.
func (r *Registry) RemoteCheck(ctx context.Context, key, publicKey, after string) ([]RemoteMessage, error) {
	return r.remoteInbox(ctx, key, after, &publicKey)
}

func (r *Registry) remoteInbox(ctx context.Context, key, after string, publicKey *string) ([]RemoteMessage, error) {
	if after != "" && !clientapi.ValidID(after) {
		return nil, ErrDenied
	}
	var messages []RemoteMessage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		var params dbgen.RemoteIncomingParams
		if publicKey == nil {
			a, err := q.RemoteByKey(ctx, tokenDigest(key))
			if err != nil {
				return requiredRow(err)
			}
			params.AgentID = a.AgentID
		} else {
			row, err := remoteListener(ctx, q, key, *publicKey)
			if err != nil {
				return err
			}
			params.AgentID = row.AgentID
			params.Automated = 1
		}
		if after != "" {
			anchor, err := q.RemoteAnchor(ctx, dbgen.RemoteAnchorParams{
				AgentID: params.AgentID, ID: after, Automated: params.Automated,
			})
			if err != nil {
				return requiredRow(err)
			}
			params.AfterSequence = anchor
		}
		rows, err := q.RemoteIncoming(ctx, params)
		if err != nil {
			return err
		}
		messages = make([]RemoteMessage, len(rows))
		for i, row := range rows {
			messages[i] = RemoteMessage{
				ThreadID: row.ThreadID, ID: row.ID, From: row.Sender,
				Body: row.Body, ReplyTo: row.ReplyTo, At: time.Unix(0, row.AtNs).UTC(),
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return messages, nil
}

func (r *Registry) RemoteAck(ctx context.Context, key, threadID, id string) error {
	if !clientapi.ValidID(threadID) || !clientapi.ValidID(id) {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		a, err := q.RemoteByKey(ctx, tokenDigest(key))
		if err != nil {
			return requiredRow(err)
		}
		row, err := incomingTarget(ctx, q, a.AgentID, "all", id)
		if err != nil {
			return err
		}
		if row.ThreadID != threadID || row.Attachment != "" || row.MessageType != "message" {
			return ErrDenied
		}
		return q.AcknowledgeClientMessage(ctx, dbgen.AcknowledgeClientMessageParams{ClientID: a.AgentID, MessageID: id})
	})
}
