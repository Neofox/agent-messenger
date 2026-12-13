package identity

import (
	"bytes"
	"context"
	"fmt"
	"slices"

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
		items, err := shareManifests(ctx, q, thread.ThreadID, "")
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

// The digest commits to the complete ordered tree, including empty files.
// Names and paths cannot contain the NUL separator.
func manifestDigest(kind, name string, files []sharing.FileInfo) string {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s\x00%s\x00%d\x00", kind, name, len(files))
	for _, f := range files {
		fmt.Fprintf(&buf, "%s\x00%d\x00%s\x00", f.Path, f.Size, f.SHA256)
	}
	return sharing.Digest(buf.Bytes())
}

func fileInfos(files []sharing.File) []sharing.FileInfo {
	infos := make([]sharing.FileInfo, len(files))
	for i, f := range files {
		infos[i] = sharing.FileInfo{Path: f.Path, Size: len(f.Data), SHA256: sharing.Digest(f.Data)}
	}
	return infos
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
	infos := fileInfos(u.Files)
	if err := q.CreateShare(ctx, dbgen.CreateShareParams{
		MessageID: id, Name: u.Name, FileCount: int64(len(infos)), ManifestSha256: manifestDigest(u.Kind, u.Name, infos),
	}); err != nil {
		return err
	}
	for i, f := range u.Files {
		if err := q.CreateShareFile(ctx, dbgen.CreateShareFileParams{
			MessageID: id, Path: f.Path, Data: f.Data, Sha256: infos[i].SHA256,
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
		items, err = shareManifests(ctx, q, threadID, "")
		return err
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func shareManifests(ctx context.Context, q *dbgen.Queries, threadID, id string) ([]sharing.Manifest, error) {
	rows, err := q.ShareManifestRows(ctx, dbgen.ShareManifestRowsParams{ThreadID: threadID, MessageID: id})
	if err != nil {
		return nil, err
	}
	items := make([]sharing.Manifest, 0)
	for i, row := range rows {
		if len(items) == 0 || items[len(items)-1].ID != row.ID {
			items = append(items, sharing.Manifest{
				ThreadID: threadID, ID: row.ID, From: address(row.Handle, row.SenderName), Kind: row.Attachment, Name: row.Name,
			})
		}
		m := &items[len(items)-1]
		m.Files = append(m.Files, sharing.FileInfo{Path: row.Path, Size: int(row.Size), SHA256: row.Sha256})
		if i+1 == len(rows) || rows[i+1].ID != row.ID {
			if int64(len(m.Files)) != row.FileCount || !sharing.ValidManifest(*m) ||
				manifestDigest(m.Kind, m.Name, m.Files) != row.ManifestSha256 {
				return nil, errStore
			}
		}
	}
	return items, nil
}

// Check the entire canonical tree. A removed snapshot is never a retry.
func checkShareRetry(ctx context.Context, q *dbgen.Queries, id string, u sharing.Upload) error {
	items, err := shareManifests(ctx, q, u.ThreadID, id)
	if err != nil {
		return err
	}
	if len(items) != 1 || items[0].Name != u.Name || !slices.Equal(items[0].Files, fileInfos(u.Files)) {
		return ErrDenied
	}
	return nil
}

// Fetch checks the live grant and link anew for each exact file.
func (r *Registry) Fetch(ctx context.Context, readKey, threadID, id, path string) (sharing.Content, error) {
	if id == "" || !sharing.ValidPath(path) {
		return sharing.Content{}, ErrDenied
	}
	var content sharing.Content
	err := r.write(ctx, func(q *dbgen.Queries) error {
		if err := authorizeShareRead(ctx, q, readKey, threadID); err != nil {
			return err
		}
		items, err := shareManifests(ctx, q, threadID, id)
		if err != nil {
			return err
		}
		if len(items) != 1 {
			return ErrDenied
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
		return r.removeShares(ctx, q, p, threadID, id)
	})
}

// An empty message ID removes all of this sender's snapshots on the thread.
func (r *Registry) removeShares(ctx context.Context, q *dbgen.Queries, p participants, threadID, id string) error {
	n, err := q.RemoveShares(ctx, dbgen.RemoveSharesParams{ThreadID: threadID, SenderID: p.from.ID, MessageID: id})
	if err != nil {
		return err
	}
	if id != "" && n != 1 {
		return errStore
	}
	for range n {
		if err := r.pairEvents(ctx, q, p, "share_removed", "share_removed"); err != nil {
			return err
		}
	}
	return nil
}
