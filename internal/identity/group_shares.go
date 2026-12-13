package identity

import (
	"context"
	"database/sql"

	"agent-messenger/internal/identity/dbgen"
	"agent-messenger/internal/sharing"
)

// GroupShare commits one snapshot and its generic post for the reviewed audience.
func (r *Registry) GroupShare(ctx context.Context, sendKey string, u sharing.GroupUpload) (string, error) {
	if !sharing.ValidGroupUpload(u) {
		return "", ErrDenied
	}
	return r.deliverGroup(ctx, sendKey, u.GroupID, u.Audience, u.Key, "Shared a "+u.Kind+".", "", &u)
}

func (a groupAccess) shares() shareScope {
	return shareScope{groupID: a.group.ID, joinedAfter: a.joinedAfter}
}

// GroupShares returns only snapshots posted since the caller's latest join.
func (r *Registry) GroupShares(ctx context.Context, readKey, groupID string) ([]sharing.GroupManifest, error) {
	var items []sharing.GroupManifest
	err := r.write(ctx, func(q *dbgen.Queries) error {
		a, err := authorizeGroup(ctx, q, readKey, "read", groupID)
		if err != nil {
			return err
		}
		rows, err := a.shares().manifests(ctx, q, "")
		if err != nil {
			return err
		}
		items = make([]sharing.GroupManifest, len(rows))
		for i, m := range rows {
			items[i] = m.group(groupID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// GroupFetch rechecks membership and the visibility boundary for every file.
func (r *Registry) GroupFetch(ctx context.Context, readKey, groupID, id, path string) (sharing.GroupContent, error) {
	var content sharing.GroupContent
	err := r.write(ctx, func(q *dbgen.Queries) error {
		a, err := authorizeGroup(ctx, q, readKey, "read", groupID)
		if err != nil {
			return err
		}
		row, err := a.shares().fetch(ctx, q, id, path)
		if err != nil {
			return err
		}
		content = sharing.GroupContent{GroupID: groupID, ID: id, Path: path, Data: row.Data, SHA256: row.Sha256}
		return nil
	})
	if err != nil {
		return sharing.GroupContent{}, err
	}
	return content, nil
}

// GroupUnshare requires the original sender's current grant and visible post.
func (r *Registry) GroupUnshare(ctx context.Context, sendKey, groupID, id string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		a, err := authorizeGroup(ctx, q, sendKey, "send", groupID)
		if err != nil {
			return err
		}
		post, err := a.target(ctx, q, id, false, false)
		if err != nil {
			return err
		}
		if a.agent != post.SenderID {
			return ErrDenied
		}
		return r.withdrawGroupShare(ctx, q, a.group.Name, id, post.SenderID, post.Attachment)
	})
}

func (r *Registry) withdrawGroupShare(ctx context.Context, q *dbgen.Queries, name, id, sender, attachment string) error {
	switch attachment {
	case "removed":
		return nil
	case "file", "folder":
		return r.deleteGroupShare(ctx, q, name, id, sender)
	default:
		return ErrDenied
	}
}

// An empty sender selects all uploads when the whole group closes.
func (r *Registry) removeGroupShares(ctx context.Context, q *dbgen.Queries, groupID, name, sender string) error {
	targets, err := q.GroupShareTargets(ctx, dbgen.GroupShareTargetsParams{GroupID: groupID, SenderID: sender})
	if err != nil {
		return err
	}
	for _, t := range targets {
		if err := r.deleteGroupShare(ctx, q, name, t.ID, t.SenderID); err != nil {
			return err
		}
	}
	return nil
}

func (r *Registry) deleteGroupShare(ctx context.Context, q *dbgen.Queries, name, id, sender string) error {
	n, err := q.RemoveGroupShare(ctx, sql.NullString{String: id, Valid: true})
	if err != nil {
		return err
	}
	if n != 1 {
		return errStore
	}
	return r.groupEvent(ctx, q, "group_share_removed", name, sender)
}
