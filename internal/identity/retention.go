package identity

import (
	"context"
	"database/sql"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// Retention applies to a persistent owner's outgoing content in every project.
type Retention struct {
	Messages string `json:"messages"`
	Files    string `json:"files"`
}

func (p Retention) Valid() bool {
	_, messages := periods[p.Messages]
	_, files := periods[p.Files]
	return messages && files
}

var periods = map[string]time.Duration{
	"1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour,
	"90d": 90 * 24 * time.Hour, "forever": 0,
}

func cutoff(now time.Time, period string) sql.NullInt64 {
	duration := periods[period]
	return sql.NullInt64{Int64: now.Add(-duration).UnixNano(), Valid: duration != 0}
}

// Retention returns only the authenticated owner's policy.
func (r *Registry) Retention(ctx context.Context, ownerToken string) (Retention, error) {
	var policy Retention
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		row, err := q.OwnerRetention(ctx, owner.ID)
		if err != nil {
			return requiredRow(err)
		}
		policy = Retention{Messages: row.MessageRetention, Files: row.FileRetention}
		return nil
	})
	if err != nil {
		return Retention{}, err
	}
	return policy, nil
}

// SetRetention replaces both periods in one owner action.
func (r *Registry) SetRetention(ctx context.Context, ownerToken string, policy Retention) error {
	if !policy.Valid() {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		n, err := q.SetOwnerRetention(ctx, dbgen.SetOwnerRetentionParams{
			OwnerID: owner.ID, MessageRetention: policy.Messages, FileRetention: policy.Files,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		now := r.retentionTime(ctx)
		if err := q.AppendEvent(ctx, dbgen.AppendEventParams{
			OwnerID: owner.ID, Kind: "retention_changed", AtNs: now.UnixNano(),
		}); err != nil {
			return err
		}
		// write already applied the old policy, so extending cannot restore
		// anything. Shortening must take effect in this same commit.
		_, err = expireContent(ctx, q, now)
		return err
	})
}

type retentionTimeKey struct{}

// WithRetentionTime pins deadline checks across a single dashboard operation.
// Use only while holding the service lock, never across separate requests.
func (r *Registry) WithRetentionTime(ctx context.Context) context.Context {
	return context.WithValue(ctx, retentionTimeKey{}, r.now())
}

func (r *Registry) retentionTime(ctx context.Context) time.Time {
	if now, ok := ctx.Value(retentionTimeKey{}).(time.Time); ok {
		return now
	}
	return r.now()
}

// Expire enforces deadlines even when the profile is otherwise idle.
func (r *Registry) Expire(ctx context.Context) error {
	return r.write(ctx, nil)
}

// expireContent runs under the registry write lock. A profile has at most two
// owners. All posts in the batch share one deadline check and one event per
// affected owner, including the other side of a visible Household link.
func expireContent(ctx context.Context, q *dbgen.Queries, now time.Time) (bool, error) {
	// Remove fixed enrollments at their boundary, including on a denied
	// automatic read. A clock adjustment cannot bring expired consent back.
	expired, err := q.ExpireGuestListeners(ctx, now.Unix())
	if err != nil {
		return false, err
	}
	remoteExpired, err := q.ExpireRemoteListeners(ctx, now.Unix())
	if err != nil {
		return false, err
	}
	// A deadline ends the work without deleting or acknowledging any mail.
	tasks, err := q.DueTasks(ctx, now.UnixNano())
	if err != nil {
		return false, err
	}
	for _, task := range tasks {
		if err := q.ExpireTask(ctx, task.ID); err != nil {
			return false, err
		}
		if err := bindClosedAction(ctx, q, task.ID, task.Decision); err != nil {
			return false, err
		}
		if err := q.AppendEvent(ctx, dbgen.AppendEventParams{
			OwnerID: task.OwnerID, AtNs: now.UnixNano(), Kind: "task_expired",
			AgentID: task.SenderID, Name: task.Name, Scope: task.Recipient,
		}); err != nil {
			return false, err
		}
	}
	policies, err := q.RetentionPolicies(ctx)
	if err != nil {
		return false, err
	}
	affected := make(map[string]bool)
	for _, row := range policies {
		policy := Retention{Messages: row.MessageRetention, Files: row.FileRetention}
		if !policy.Valid() {
			return false, errStore
		}
		limits := dbgen.DueContentParams{
			OwnerID: row.OwnerID, MessageCutoff: cutoff(now, policy.Messages), FileCutoff: cutoff(now, policy.Files),
		}
		due, err := q.DueContent(ctx, limits)
		if err != nil {
			return false, err
		}
		for _, post := range due {
			if err := expirePost(ctx, q, post, limits.MessageCutoff); err != nil {
				return false, err
			}
			affected[row.OwnerID] = true
			if post.PeerOwner != "" {
				affected[post.PeerOwner] = true
			}
		}
	}
	for owner := range affected {
		if err := q.AppendEvent(ctx, dbgen.AppendEventParams{OwnerID: owner, Kind: "content_expired", AtNs: now.UnixNano()}); err != nil {
			return false, err
		}
	}
	return expired != 0 || remoteExpired != 0 || len(tasks) != 0 || len(affected) != 0, nil
}

func expirePost(ctx context.Context, q *dbgen.Queries, post dbgen.DueContentRow, messages sql.NullInt64) error {
	if post.Attachment == "file" || post.Attachment == "folder" {
		// Deleting the root cascades to every file. The existing trigger
		// marks the note removed unless the note itself is also due.
		remove := q.RemoveDirectShare
		if post.Grouped != 0 {
			remove = q.RemoveGroupShare
		}
		n, err := remove(ctx, sql.NullString{String: post.ID, Valid: true})
		if err != nil {
			return err
		}
		if n != 1 {
			return errStore
		}
	}
	if !messages.Valid || post.AtNs > messages.Int64 {
		return nil
	}
	if post.PendingID != "" {
		if err := q.SetPairState(ctx, dbgen.SetPairStateParams{ID: post.PendingID, State: "closed"}); err != nil {
			return err
		}
	}
	if post.Grouped != 0 {
		return q.ExpireGroup(ctx, post.ID)
	}
	if err := q.ExpireTask(ctx, post.ID); err != nil {
		return err
	}
	if err := q.ClearActionDigest(ctx, post.ID); err != nil {
		return err
	}
	return q.ExpireDirect(ctx, post.ID)
}
