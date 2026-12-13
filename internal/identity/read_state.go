package identity

import (
	"context"

	"agent-messenger/internal/identity/dbgen"
)

// MarkOwnerRead advances only this owner's position through the exact
// incoming target. A newer arrival has a greater sequence even at equal times.
func (r *Registry) MarkOwnerRead(ctx context.Context, ownerToken, threadID, id string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		sequence, err := q.OwnerIncomingSequence(ctx, dbgen.OwnerIncomingSequenceParams{
			OwnerID: owner.ID, ThreadID: threadID, MessageID: id,
		})
		if err != nil {
			return requiredRow(err)
		}
		return q.AdvanceOwnerRead(ctx, dbgen.AdvanceOwnerReadParams{
			OwnerID: owner.ID, ThreadID: threadID, ThroughSequence: sequence,
		})
	})
}

// ClientAck removes one incoming message from the terminal queue, preserving
// history, exact reads and all other messages, including earlier work.
func (r *Registry) ClientAck(ctx context.Context, readKey, threadID, id string) error {
	if threadID == "" || id == "" {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		clientID, rows, err := clientIncomingRows(ctx, q, readKey, threadID, id)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return ErrDenied
		}
		return q.AcknowledgeClientMessage(ctx, dbgen.AcknowledgeClientMessageParams{
			ClientID: clientID, MessageID: id,
		})
	})
}
