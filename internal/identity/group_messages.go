package identity

import (
	"context"
	"slices"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
	"agent-messenger/internal/sharing"
)

type groupAccess struct {
	group       dbgen.LiveGroup
	agent       string
	joinedAfter int64
}

// Recheck the complete roster, scope and membership under the transaction
// lock. The boundary is exclusive and applies to every client operation.
func authorizeGroup(ctx context.Context, q *dbgen.Queries, token, scope, groupID string) (groupAccess, error) {
	agent, err := activeClient(ctx, q, token, scope)
	if err != nil {
		return groupAccess{}, err
	}
	g, err := q.LiveGroupByID(ctx, groupID)
	if err != nil {
		return groupAccess{}, requiredRow(err)
	}
	if g.State != "active" {
		return groupAccess{}, ErrDenied
	}
	after, err := q.GroupMembership(ctx, dbgen.GroupMembershipParams{GroupID: groupID, AgentID: agent})
	if err != nil {
		return groupAccess{}, requiredRow(err)
	}
	return groupAccess{group: g, agent: agent, joinedAfter: after}, nil
}

// GroupSend binds the post and any retry to the same current audience.
func (r *Registry) GroupSend(ctx context.Context, sendKey, groupID, audience, key, body, replyTo string) (string, error) {
	if !clientapi.ValidMessage(key, body) || audience == "" {
		return "", ErrDenied
	}
	return r.deliverGroup(ctx, sendKey, groupID, audience, key, body, replyTo, nil)
}

func (r *Registry) deliverGroup(ctx context.Context, sendKey, groupID, audience, key, body, replyTo string, upload *sharing.GroupUpload) (string, error) {
	var id, attachment string
	if upload != nil {
		attachment = upload.Kind
	}
	err := r.write(ctx, func(q *dbgen.Queries) error {
		access, err := authorizeGroup(ctx, q, sendKey, "send", groupID)
		if err != nil {
			return err
		}
		g := access.group
		if g.Audience != audience {
			return ErrDenied
		}
		id, err = senderRetry(ctx, q, access.agent, key, "post")
		if err != nil {
			return err
		}
		if id != "" {
			prior, err := q.GroupPost(ctx, dbgen.GroupPostParams{GroupID: groupID, ID: id})
			if err != nil {
				return requiredRow(err)
			}
			if prior.Audience != audience || prior.Body != body || prior.ReplyTo != replyTo ||
				prior.Position <= access.joinedAfter || prior.Attachment != attachment {
				return ErrDenied
			}
			if upload != nil {
				return access.shares().checkRetry(ctx, q, id, upload.Name, upload.Files)
			}
			return nil
		}
		if g.Posts >= 50 {
			return ErrDenied
		}
		if replyTo != "" {
			if _, err := q.SharedReplyTarget(ctx, dbgen.SharedReplyTargetParams{GroupID: groupID, ID: replyTo}); err != nil {
				return requiredRow(err)
			}
		}
		id = newID()
		now := r.now().UnixNano()
		if err := allowPost(ctx, q, "group", groupID, access.agent, now, false); err != nil {
			return err
		}
		if err := q.CreateGroupMessage(ctx, dbgen.CreateGroupMessageParams{
			GroupID: groupID, Position: g.Posts + 1, ID: id, SenderID: access.agent, RequestKey: key,
			Audience: audience, Body: body, ReplyTo: replyTo, Attachment: attachment, AtNs: now,
		}); err != nil {
			return err
		}
		if upload != nil {
			if err := access.shares().save(ctx, q, id, upload.Kind, upload.Name, upload.Files); err != nil {
				return err
			}
			return r.groupEvent(ctx, q, "group_share_sent", g.Name, access.agent)
		}
		return r.groupEvent(ctx, q, "group_message", g.Name, access.agent)
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func groupMessage(g dbgen.LiveGroup, row dbgen.GroupEntriesRow) GroupMessage {
	return GroupMessage{GroupItem: GroupItem{
		GroupID: g.ID, ID: row.ID, From: address(g.Handle, row.Name), ReplyTo: row.ReplyTo, Attachment: row.Attachment, At: time.Unix(0, row.AtNs).UTC(),
	}, Body: row.Body}
}

// Target lookup ignores acknowledgements so an acknowledged post is still
// readable, usable as an anchor and safe to acknowledge again.
func (a groupAccess) target(ctx context.Context, q *dbgen.Queries, id string, incoming, body bool) (dbgen.GroupEntriesRow, error) {
	if id == "" {
		return dbgen.GroupEntriesRow{}, ErrDenied
	}
	params := dbgen.GroupEntriesParams{GroupID: a.group.ID, JoinedAfter: a.joinedAfter, MessageID: id}
	if body {
		params.IncludeBody = 1
	}
	rows, err := q.GroupEntries(ctx, params)
	if err != nil {
		return dbgen.GroupEntriesRow{}, err
	}
	if len(rows) != 1 || incoming && rows[0].SenderID == a.agent {
		return dbgen.GroupEntriesRow{}, ErrDenied
	}
	return rows[0], nil
}

// GroupInbox returns oldest outstanding incoming posts first.
func (r *Registry) GroupInbox(ctx context.Context, readKey, groupID, after string) (GroupPage, error) {
	return r.groupPage(ctx, readKey, groupID, after, true)
}

// GroupHistory returns visible posts in both directions, newest first.
func (r *Registry) GroupHistory(ctx context.Context, readKey, groupID, before string) (GroupPage, error) {
	return r.groupPage(ctx, readKey, groupID, before, false)
}

func (r *Registry) groupPage(ctx context.Context, readKey, groupID, anchor string, inbox bool) (GroupPage, error) {
	var page GroupPage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		access, err := authorizeGroup(ctx, q, readKey, "read", groupID)
		if err != nil {
			return err
		}
		params := dbgen.GroupEntriesParams{GroupID: groupID, JoinedAfter: access.joinedAfter}
		if inbox {
			params.RecipientID = access.agent
		}
		if anchor != "" {
			row, err := access.target(ctx, q, anchor, inbox, false)
			if err != nil {
				return err
			}
			if inbox {
				params.JoinedAfter = row.Position
			} else {
				params.BeforePosition = row.Position
			}
		}
		// A group contains at most 50 metadata rows.
		rows, err := q.GroupEntries(ctx, params)
		if err != nil {
			return err
		}
		if !inbox {
			slices.Reverse(rows)
		}
		count := min(25, len(rows))
		page.Items = make([]GroupItem, count)
		for i, row := range rows[:count] {
			page.Items[i] = groupMessage(access.group, row).GroupItem
		}
		if len(rows) > count {
			page.Next = rows[count-1].ID
			page.Remaining = len(rows) - count
		}
		return nil
	})
	if err != nil {
		return GroupPage{}, err
	}
	return page, nil
}

// GroupRead retrieves one visible post without advancing progress.
func (r *Registry) GroupRead(ctx context.Context, readKey, groupID, id string) (GroupMessage, error) {
	var message GroupMessage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		access, err := authorizeGroup(ctx, q, readKey, "read", groupID)
		if err != nil {
			return err
		}
		row, err := access.target(ctx, q, id, false, true)
		if err != nil {
			return err
		}
		message = groupMessage(access.group, row)
		return nil
	})
	if err != nil {
		return GroupMessage{}, err
	}
	return message, nil
}

// GroupAck acknowledges only the caller's own incoming delivery.
func (r *Registry) GroupAck(ctx context.Context, readKey, groupID, id string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		access, err := authorizeGroup(ctx, q, readKey, "read", groupID)
		if err != nil {
			return err
		}
		row, err := access.target(ctx, q, id, true, false)
		if err != nil {
			return err
		}
		return q.AcknowledgeGroupMessage(ctx, dbgen.AcknowledgeGroupMessageParams{GroupID: groupID, AgentID: access.agent, Position: row.Position})
	})
}
