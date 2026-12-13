package identity

import (
	"context"
	"math"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// TaskInboxPage lists open work in deadline and task ID order.
type TaskInboxPage struct {
	Items     []TaskInboxItem `json:"items"`
	Remaining int             `json:"remaining"`
	Next      string          `json:"next,omitempty"`
}

// TaskInboxItem names both participants and references the exact deliveries.
type TaskInboxItem struct {
	ThreadID   string `json:"threadId"`
	ID         string `json:"id"`
	From       string `json:"from"`
	NextActor  string `json:"nextActor"`
	NextAction string `json:"nextAction"`
	State      string `json:"state"`
	Deadline   string `json:"deadline"`
	Latest     string `json:"latest"`
	Approval   string `json:"approval,omitempty"`
}

// ClientTaskInbox checks the grant, cursor and live contacts in one expiry
// transaction. Listing work does not acknowledge its associated messages.
func (r *Registry) ClientTaskInbox(ctx context.Context, readKey, after string) (TaskInboxPage, error) {
	var page TaskInboxPage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		client, err := activeClientRow(ctx, q, readKey, "read")
		if err != nil {
			return err
		}
		params := dbgen.ClientTaskInboxParams{ClientID: client.ID, AfterDeadline: math.MinInt64}
		if after != "" {
			anchors, err := q.ClientTaskInbox(ctx, dbgen.ClientTaskInboxParams{ClientID: client.ID, TaskID: after})
			if err != nil {
				return err
			}
			if len(anchors) != 1 {
				return ErrDenied
			}
			params.AfterDeadline, params.AfterID = anchors[0].DeadlineNs, after
		}
		rows, err := q.ClientTaskInbox(ctx, params)
		if err != nil {
			return err
		}
		page.Items = make([]TaskInboxItem, len(rows))
		for i, row := range rows {
			page.Items[i] = taskInboxItem(client.Handle, row)
		}
		if len(rows) > 0 {
			page.Remaining, page.Next, err = pageContinuation(rows[0].Total, len(rows), rows[len(rows)-1].ID)
		}
		return err
	})
	if err != nil {
		return TaskInboxPage{}, err
	}
	return page, nil
}

func taskInboxItem(handle string, row dbgen.ClientTaskInboxRow) TaskInboxItem {
	from, actor := row.Initiator, row.Recipient
	if row.SenderID != row.InitiatorID {
		from, actor = actor, from
	}
	next, action := address(handle, actor), "decide"
	switch {
	case row.Approval == "pending":
		next, action = "@"+handle, "approve"
	case row.Approval == "approved":
		action = "execute"
	case row.State == "accepted":
		action = "report"
	}
	return TaskInboxItem{
		ThreadID: row.ThreadID, ID: row.ID, From: address(handle, from), NextActor: next,
		NextAction: action, State: row.State, Deadline: time.Unix(0, row.DeadlineNs).UTC().Format(time.RFC3339),
		Latest: row.Latest, Approval: row.Approval,
	}
}
