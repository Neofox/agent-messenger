package identity

import (
	"context"

	"agent-messenger/internal/identity/dbgen"
)

// ContactNotice identifies one introduction initiated by the caller that
// has been accepted and is still active.
type ContactNotice struct {
	ThreadID, Peer string
}

type NoticePage struct {
	Items     []ContactNotice
	Next      string
	Remaining int
}

// ClientNotices lists one page of the caller's live outbound approvals.
// An anchor must still belong to that same set in this transaction.
func (r *Registry) ClientNotices(ctx context.Context, readKey, after string) (NoticePage, error) {
	var page NoticePage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		clientID, err := activeClient(ctx, q, readKey, "read")
		if err != nil {
			return err
		}
		params := dbgen.ClientNoticesParams{ClientID: clientID}
		if after != "" {
			anchors, err := q.ClientNotices(ctx, dbgen.ClientNoticesParams{ClientID: clientID, ThreadID: after})
			if err != nil {
				return err
			}
			if len(anchors) != 1 {
				return ErrDenied
			}
			params.AfterSequence = anchors[0].Sequence
		}
		rows, err := q.ClientNotices(ctx, params)
		if err != nil {
			return err
		}
		page.Items = make([]ContactNotice, 0, len(rows))
		for _, row := range rows {
			page.Items = append(page.Items, ContactNotice{ThreadID: row.ThreadID, Peer: address(row.Handle, row.Name)})
		}
		if len(rows) > 0 {
			page.Remaining, page.Next, err = pageContinuation(rows[0].Total, len(rows), rows[len(rows)-1].ThreadID)
		}
		return err
	})
	if err != nil {
		return NoticePage{}, err
	}
	return page, nil
}
