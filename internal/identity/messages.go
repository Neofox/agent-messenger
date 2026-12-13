package identity

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agent-messenger/internal/identity/dbgen"
)

// DirectMessage contains only the content and metadata visible to a participant.
type DirectMessage struct {
	ID, SenderID, Body, ReplyTo string
	At                          time.Time
}

func directMessage(row dbgen.DirectMessage) DirectMessage {
	return DirectMessage{
		ID: row.ID, SenderID: row.SenderID, Body: row.Body, ReplyTo: row.ReplyTo,
		At: time.Unix(0, row.AtNs).UTC(),
	}
}

var senderKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func validMessage(key, body string) bool {
	return senderKey.MatchString(key) && len(body) <= 512 && utf8.ValidString(body) && strings.TrimSpace(body) != ""
}

// authorizedSender orients the active pair with the sender first.
func authorizedSender(ctx context.Context, q *dbgen.Queries, token, threadID string) (participants, error) {
	agent, err := q.ActiveAgent(ctx, dbgen.ActiveAgentParams{TokenDigest: tokenDigest(token), Scope: "send"})
	if err != nil {
		return participants{}, requiredRow(err)
	}
	pair, err := q.OpenPairByID(ctx, threadID)
	if err != nil {
		return participants{}, requiredRow(err)
	}
	if pair.State != "active" {
		return participants{}, ErrDenied
	}
	from, to := pair.InitiatorID, pair.RecipientID
	if agent.ID == to {
		from, to = to, from
	}
	if agent.ID != from {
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
	if !validMessage(key, body) {
		return "", ErrDenied
	}
	var id string
	err := r.write(ctx, func(q *dbgen.Queries) error {
		p, err := authorizedSender(ctx, q, sendKey, threadID)
		if err != nil {
			return err
		}
		previous, err := q.DirectByKey(ctx, dbgen.DirectByKeyParams{SenderID: p.from.ID, RequestKey: key})
		if err == nil {
			if previous.FirstNote || previous.ThreadID != threadID || previous.Body != body || previous.ReplyTo != replyTo {
				return ErrDenied
			}
			id = previous.ID
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		ids, err := q.ThreadMessageIDs(ctx, threadID)
		if err != nil {
			return err
		}
		if len(ids) >= 50 || (replyTo != "" && !slices.Contains(ids, replyTo)) {
			return ErrDenied
		}
		id = newID()
		if err := q.CreateDirectMessage(ctx, dbgen.CreateDirectMessageParams{
			ID: id, ThreadID: threadID, SenderID: p.from.ID, RequestKey: key, Body: body, ReplyTo: replyTo, AtNs: r.now().UnixNano(),
		}); err != nil {
			return err
		}
		return r.pairEvents(ctx, q, p, "message_sent", "message_received")
	})
	if err != nil {
		return "", err
	}
	return id, nil
}
