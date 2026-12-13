package identity

import (
	"context"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// HistoryItem is the metadata of a direct message visible to both terminals.
type HistoryItem struct {
	ThreadID, ID, From, To, Kind, Type, ReplyTo, Attachment string
	At                                                      time.Time
}

// SentMessage is an outgoing message retrieved by its author.
type SentMessage struct {
	HistoryItem
	Body string
}

// HistoryPage lists messages newest first by sequence. Next is the cursor for
// the remaining older messages, when any exist.
type HistoryPage struct {
	Items     []HistoryItem
	Remaining int
	Next      string
}

// ClientHistory lists metadata from one active link without changing progress.
func (r *Registry) ClientHistory(ctx context.Context, readKey, threadID, before string) (HistoryPage, error) {
	var page HistoryPage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		params, err := authorizedThreadHistory(ctx, q, readKey, threadID)
		if err != nil {
			return err
		}
		if before != "" {
			anchor, err := historyTarget(ctx, q, params, before)
			if err != nil {
				return err
			}
			params.BeforeSequence = anchor.Sequence
		}
		rows, err := q.ClientThreadHistory(ctx, params)
		if err != nil {
			return err
		}
		page.Items = make([]HistoryItem, 0, len(rows))
		for _, row := range rows {
			page.Items = append(page.Items, historyMetadata(row))
		}
		if len(rows) > 0 {
			page.Remaining, page.Next, err = pageContinuation(rows[0].Total, len(rows), rows[len(rows)-1].ID)
		}
		return err
	})
	if err != nil {
		return HistoryPage{}, err
	}
	return page, nil
}

// ClientSent retrieves one message only if it was sent by this terminal.
func (r *Registry) ClientSent(ctx context.Context, readKey, threadID, id string) (SentMessage, error) {
	if id == "" {
		return SentMessage{}, ErrDenied
	}
	var message SentMessage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		params, err := authorizedThreadHistory(ctx, q, readKey, threadID)
		if err != nil {
			return err
		}
		row, err := historyTarget(ctx, q, params, id)
		if err != nil {
			return err
		}
		if row.SenderID != params.ClientID {
			return ErrDenied
		}
		message.HistoryItem = historyMetadata(row)
		message.Body, err = q.ClientMessageBody(ctx, row.Sequence)
		return err
	})
	if err != nil {
		return SentMessage{}, err
	}
	return message, nil
}

func authorizedThreadHistory(ctx context.Context, q *dbgen.Queries, readKey, threadID string) (dbgen.ClientThreadHistoryParams, error) {
	clientID, err := activeClient(ctx, q, readKey, "read")
	if err != nil {
		return dbgen.ClientThreadHistoryParams{}, err
	}
	pair, err := activeParticipants(ctx, q, clientID, threadID)
	if err != nil {
		return dbgen.ClientThreadHistoryParams{}, err
	}
	return dbgen.ClientThreadHistoryParams{ThreadID: threadID, ClientID: clientID, PeerID: pair.to.ID}, nil
}

func historyTarget(ctx context.Context, q *dbgen.Queries, params dbgen.ClientThreadHistoryParams, id string) (dbgen.ClientThreadHistoryRow, error) {
	params.MessageID = id
	rows, err := q.ClientThreadHistory(ctx, params)
	if err != nil {
		return dbgen.ClientThreadHistoryRow{}, err
	}
	if len(rows) != 1 {
		return dbgen.ClientThreadHistoryRow{}, ErrDenied
	}
	return rows[0], nil
}

func historyMetadata(row dbgen.ClientThreadHistoryRow) HistoryItem {
	return HistoryItem{
		ThreadID: row.ThreadID, ID: row.ID, From: address(row.SenderHandle, row.SenderName),
		To: address(row.RecipientHandle, row.RecipientName), Kind: row.Kind, Type: row.MessageType, ReplyTo: row.ReplyTo,
		Attachment: row.Attachment, At: time.Unix(0, row.AtNs).UTC(),
	}
}
