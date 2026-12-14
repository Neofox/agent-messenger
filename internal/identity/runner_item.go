package identity

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

// ClientRunnerItem selects at most one source without acknowledgement.
// The grant, live link, automation controls and source eligibility share
// the same transaction, including when rechecking a completed model turn.
func (r *Registry) ClientRunnerItem(ctx context.Context, readKey string, req clientapi.RunnerRequest) ([]clientapi.RunnerItem, error) {
	if !req.Valid() {
		return nil, ErrDenied
	}
	items := []clientapi.RunnerItem{}
	err := r.write(ctx, func(q *dbgen.Queries) error {
		thread, err := authorizedThreadHistory(ctx, q, readKey, req.ThreadID)
		if err != nil {
			return err
		}
		if req.Mode == "reply" {
			if _, err := runnerReplyGrants(ctx, q, req.ThreadID, thread.ClientID, thread.PeerID); err != nil {
				return err
			}
			if err := allowPost(ctx, q, "thread", req.ThreadID, thread.ClientID, r.now().UnixNano(), false); err != nil {
				return err
			}
		} else if _, err := runningRoom(ctx, q, "thread", req.ThreadID); err != nil {
			return err
		}
		if req.Mode == "task" {
			task, err := q.RunnerTask(ctx, dbgen.RunnerTaskParams{
				ThreadID: req.ThreadID, PeerID: thread.PeerID, TaskID: req.ID, NowNs: r.retentionTime(ctx).UnixNano(),
			})
			if err != nil {
				return requiredRow(err)
			}
			items = append(items, clientapi.RunnerItem{
				ThreadID: req.ThreadID, ID: req.ID, Body: task.Body,
				Deadline: time.Unix(0, task.DeadlineNs).UTC().Format(time.RFC3339),
			})
			return nil
		}
		params := dbgen.RunnerTextParams{
			MaxDepth: int64(req.MaxDepth),
			ThreadID: req.ThreadID, PeerID: thread.PeerID, ClientID: thread.ClientID, MessageID: req.ID,
		}
		if req.After != "" {
			anchor, err := historyTarget(ctx, q, thread, req.After)
			if err != nil {
				return err
			}
			if anchor.SenderID != thread.PeerID {
				return ErrDenied
			}
			params.AfterSequence = anchor.Sequence
		}
		source, err := q.RunnerText(ctx, params)
		if req.ID == "" && errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return requiredRow(err)
		}
		items = append(items, clientapi.RunnerItem{ThreadID: req.ThreadID, ID: source.ID, Body: source.Body})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}
