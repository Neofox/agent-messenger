package identity

import (
	"context"
	"encoding/base64"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

func runnerReplyGrants(ctx context.Context, q *dbgen.Queries, thread, client, peer string) (dbgen.RunnerGrantsRow, error) {
	if err := checkMessageType(ctx, q, thread, "message"); err != nil {
		return dbgen.RunnerGrantsRow{}, err
	}
	grants, err := q.RunnerGrants(ctx, dbgen.RunnerGrantsParams{ClientID: client, PeerID: peer})
	return grants, requiredRow(err)
}

// ClientRunnerReply rechecks the exact pending source under the same write
// lock as insertion. A duplicate is denied, never treated as a manual retry.
func (r *Registry) ClientRunnerReply(ctx context.Context, sendKey string, req clientapi.RunnerReply) (string, error) {
	if !req.Valid() {
		return "", ErrDenied
	}
	var id string
	err := r.write(ctx, func(q *dbgen.Queries) error {
		p, err := authorizedSender(ctx, q, sendKey, req.ThreadID)
		if err != nil {
			return err
		}
		if !p.terminals() {
			return ErrDenied
		}
		grants, err := runnerReplyGrants(ctx, q, req.ThreadID, p.from.ID, p.to.ID)
		if err != nil {
			return err
		}
		if base64.RawURLEncoding.EncodeToString(grants.ReadDigest) != req.ReadDigest ||
			base64.RawURLEncoding.EncodeToString(grants.ListenDigest) != req.ListenDigest {
			return ErrDenied
		}
		source, err := q.RunnerText(ctx, dbgen.RunnerTextParams{
			ThreadID: req.ThreadID, ClientID: p.from.ID, PeerID: p.to.ID, MessageID: req.ID, MaxDepth: int64(req.MaxDepth),
		})
		if err != nil {
			return requiredRow(err)
		}
		id = newID()
		if err := createDirect(ctx, q, dbgen.CreateDirectMessageParams{
			ID: id, ThreadID: req.ThreadID, SenderID: p.from.ID, RequestKey: source.ReplyKey,
			Kind: "message", Body: req.Body, ReplyTo: source.ID, AtNs: r.now().UnixNano(),
		}, false); err != nil {
			return err
		}
		return r.pairEvents(ctx, q, p, "message_sent", "message_received")
	})
	if err != nil {
		return "", err
	}
	return id, nil
}
