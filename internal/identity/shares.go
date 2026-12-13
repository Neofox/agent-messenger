package identity

import (
	"context"

	"agent-messenger/internal/identity/dbgen"
	"agent-messenger/internal/sharing"
)

// validateShares runs under the startup lock. Match every live marker to
// an authorized, complete manifest before reading any stored bytes.
func validateShares(ctx context.Context, q *dbgen.Queries) error {
	usage, err := q.ShareUsage(ctx, "")
	if err != nil || usage.ProfileCount > sharing.MaxProfileShares || usage.ProfileBytes > sharing.MaxProfileBytes {
		return errStore
	}
	threads, err := q.ShareThreads(ctx)
	if err != nil {
		return err
	}
	var count int64
	for _, thread := range threads {
		items, err := shareManifests(ctx, q, thread.ThreadID)
		if err != nil || len(items) > sharing.MaxShares || int64(len(items)) != thread.Expected {
			return errStore
		}
		count += thread.Expected
	}
	if count != usage.ProfileCount {
		return errStore
	}
	files, err := q.ShareDigests(ctx)
	if err != nil {
		return err
	}
	for _, f := range files {
		if sharing.Digest(f.Data) != f.Sha256 {
			return errStore
		}
	}
	return nil
}

// Share delivers a generic note. The note's ID addresses the private snapshot.
func (r *Registry) Share(ctx context.Context, sendKey string, u sharing.Upload) (string, error) {
	if !sharing.ValidUpload(u) {
		return "", ErrDenied
	}
	return r.deliver(ctx, sendKey, u.ThreadID, u.Key, "Shared a "+u.Kind+".", "", &u)
}

func saveShare(ctx context.Context, q *dbgen.Queries, id string, u sharing.Upload) error {
	usage, err := q.ShareUsage(ctx, u.ThreadID)
	if err != nil {
		return err
	}
	if usage.ProfileCount >= sharing.MaxProfileShares || usage.ThreadCount >= sharing.MaxShares {
		return ErrDenied
	}
	for _, f := range u.Files {
		usage.ProfileBytes += int64(len(f.Data))
	}
	if usage.ProfileBytes > sharing.MaxProfileBytes {
		return ErrDenied
	}
	if err := q.CreateShare(ctx, dbgen.CreateShareParams{MessageID: id, Name: u.Name}); err != nil {
		return err
	}
	for _, f := range u.Files {
		if err := q.CreateShareFile(ctx, dbgen.CreateShareFileParams{
			MessageID: id, Path: f.Path, Data: f.Data, Sha256: sharing.Digest(f.Data),
		}); err != nil {
			return err
		}
	}
	return nil
}

// Both sides can read a snapshot, independently of who initiated the link.
func authorizeShareRead(ctx context.Context, q *dbgen.Queries, key, threadID string) error {
	client, err := activeClient(ctx, q, key, "read")
	if err != nil {
		return err
	}
	_, err = activeParticipants(ctx, q, client, threadID)
	return err
}

// Shares lists metadata in message order and paths in bytewise order.
func (r *Registry) Shares(ctx context.Context, readKey, threadID string) ([]sharing.Manifest, error) {
	var items []sharing.Manifest
	err := r.write(ctx, func(q *dbgen.Queries) error {
		if err := authorizeShareRead(ctx, q, readKey, threadID); err != nil {
			return err
		}
		var err error
		items, err = shareManifests(ctx, q, threadID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func shareManifests(ctx context.Context, q *dbgen.Queries, threadID string) ([]sharing.Manifest, error) {
	rows, err := q.ShareManifestRows(ctx, threadID)
	if err != nil {
		return nil, err
	}
	items := make([]sharing.Manifest, 0)
	for _, row := range rows {
		if len(items) == 0 || items[len(items)-1].ID != row.ID {
			items = append(items, sharing.Manifest{
				ThreadID: threadID, ID: row.ID, From: address(row.Handle, row.SenderName), Kind: row.Attachment, Name: row.Name,
			})
		}
		m := &items[len(items)-1]
		m.Files = append(m.Files, sharing.FileInfo{Path: row.Path, Size: int(row.Size), SHA256: row.Sha256})
	}
	for _, m := range items {
		if !sharing.ValidManifest(m) {
			return nil, errStore
		}
	}
	return items, nil
}

// Check the entire canonical tree. A removed snapshot is never a retry.
func checkShareRetry(ctx context.Context, q *dbgen.Queries, id string, u sharing.Upload) error {
	items, err := shareManifests(ctx, q, u.ThreadID)
	if err != nil {
		return err
	}
	for _, m := range items {
		if m.ID != id || m.Name != u.Name || len(m.Files) != len(u.Files) {
			continue
		}
		for i, f := range u.Files {
			info := m.Files[i]
			if info.Path != f.Path || info.Size != len(f.Data) || info.SHA256 != sharing.Digest(f.Data) {
				return ErrDenied
			}
		}
		return nil
	}
	return ErrDenied
}

// Fetch checks the live grant and link anew for each exact file.
func (r *Registry) Fetch(ctx context.Context, readKey, threadID, id, path string) (sharing.Content, error) {
	if !sharing.ValidPath(path) {
		return sharing.Content{}, ErrDenied
	}
	var content sharing.Content
	err := r.write(ctx, func(q *dbgen.Queries) error {
		if err := authorizeShareRead(ctx, q, readKey, threadID); err != nil {
			return err
		}
		row, err := q.FetchShareFile(ctx, dbgen.FetchShareFileParams{ThreadID: threadID, MessageID: id, Path: path})
		if err != nil {
			return requiredRow(err)
		}
		if len(row.Data) > sharing.MaxBytes || sharing.Digest(row.Data) != row.Sha256 {
			return errStore
		}
		if row.Data == nil {
			row.Data = []byte{}
		}
		content = sharing.Content{ThreadID: threadID, ID: id, Path: path, Data: row.Data, SHA256: row.Sha256}
		return nil
	})
	if err != nil {
		return sharing.Content{}, err
	}
	return content, nil
}

// Unshare requires a current send grant belonging to the original sender.
func (r *Registry) Unshare(ctx context.Context, sendKey, threadID, id string) error {
	return r.unshare(ctx, sendKey, threadID, id, false)
}

// OwnerUnshare checks the sending terminal's owner independently of its grants.
func (r *Registry) OwnerUnshare(ctx context.Context, ownerToken, threadID, id string) error {
	return r.unshare(ctx, ownerToken, threadID, id, true)
}

func (r *Registry) unshare(ctx context.Context, token, threadID, id string, asOwner bool) error {
	if id == "" {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		row, err := q.ShareSender(ctx, dbgen.ShareSenderParams{ThreadID: threadID, ID: id})
		if err != nil {
			return requiredRow(err)
		}
		p, err := activeParticipants(ctx, q, row.SenderID, threadID)
		if err != nil {
			return err
		}
		if !p.terminals() {
			return ErrDenied
		}
		if asOwner {
			owner, err := lookupOwner(ctx, q, token)
			if err != nil {
				return err
			}
			if owner.ID != p.from.OwnerID {
				return ErrDenied
			}
		} else {
			sender, err := activeClient(ctx, q, token, "send")
			if err != nil {
				return err
			}
			if sender != p.from.ID {
				return ErrDenied
			}
		}
		if row.Attachment == "removed" {
			return nil
		}
		return r.removeShares(ctx, q, p, dbgen.RemoveSharesParams{ThreadID: threadID, SenderID: row.SenderID, MessageID: id})
	})
}

// Lifecycle changes may select one sender or the whole thread. Notify both
// owners in the same transaction as the file deletion and tombstone.
func (r *Registry) removeShares(ctx context.Context, q *dbgen.Queries, p participants, filter dbgen.RemoveSharesParams) error {
	n, err := q.RemoveShares(ctx, filter)
	if err != nil {
		return err
	}
	if filter.MessageID != "" && n != 1 {
		return errStore
	}
	for range n {
		if err := r.pairEvents(ctx, q, p, "share_removed", "share_removed"); err != nil {
			return err
		}
	}
	return nil
}
