package identity

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"agent-messenger/internal/identity/dbgen"
	"agent-messenger/internal/sharing"
)

// Exactly one conversation ID is set. The group boundary is exclusive.
type shareScope struct {
	threadID, groupID string
	joinedAfter       int64
}

type storedManifest struct {
	shareID              int64
	ID, From, Kind, Name string
	Files                []sharing.FileInfo
}

func (m storedManifest) direct(id string) sharing.Manifest {
	return sharing.Manifest{ThreadID: id, ID: m.ID, From: m.From, Kind: m.Kind, Name: m.Name, Files: m.Files}
}

func (m storedManifest) group(id string) sharing.GroupManifest {
	return sharing.GroupManifest{GroupID: id, ID: m.ID, From: m.From, Kind: m.Kind, Name: m.Name, Files: m.Files}
}

func (s shareScope) valid(m storedManifest) bool {
	if s.groupID != "" {
		return sharing.ValidGroupManifest(m.group(s.groupID))
	}
	return sharing.ValidManifest(m.direct(s.threadID))
}

// validateShares runs under the startup lock. Match every live marker to
// an authorized, complete manifest before reading any stored bytes.
func validateShares(ctx context.Context, q *dbgen.Queries) error {
	usage, err := q.ShareUsage(ctx, dbgen.ShareUsageParams{})
	if err != nil || usage.ProfileCount > sharing.MaxProfileShares || usage.ProfileBytes > sharing.MaxProfileBytes {
		return errStore
	}
	conversations, err := q.ShareConversations(ctx)
	if err != nil {
		return err
	}
	var count int64
	for _, c := range conversations {
		scope := shareScope{threadID: c.ThreadID, groupID: c.GroupID}
		items, err := scope.manifests(ctx, q, "")
		if err != nil || len(items) > sharing.MaxShares || int64(len(items)) != c.Expected {
			return errStore
		}
		count += c.Expected
	}
	if count != usage.ProfileCount {
		return errStore
	}
	return validateShareBytes(ctx, q, sql.NullInt64{})
}

func validateShareBytes(ctx context.Context, q *dbgen.Queries, shareID sql.NullInt64) error {
	files, err := q.ShareDigests(ctx, shareID)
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
	return r.deliver(ctx, deliveryTarget{sendKey: sendKey, threadID: u.ThreadID}, u.Key, "Shared a "+u.Kind+".", "", "message", &u)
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

func (s shareScope) save(ctx context.Context, q *dbgen.Queries, id, kind, name string, files []sharing.File) error {
	usage, err := q.ShareUsage(ctx, dbgen.ShareUsageParams{ThreadID: s.threadID, GroupID: s.groupID})
	if err != nil {
		return err
	}
	if usage.ProfileCount >= sharing.MaxProfileShares || usage.ConversationCount >= sharing.MaxShares {
		return ErrDenied
	}
	for _, f := range files {
		usage.ProfileBytes += int64(len(f.Data))
	}
	if usage.ProfileBytes > sharing.MaxProfileBytes {
		return ErrDenied
	}
	infos := fileInfos(files)
	root, err := q.CreateShare(ctx, dbgen.CreateShareParams{
		MessageID:      sql.NullString{String: id, Valid: s.threadID != ""},
		GroupMessageID: sql.NullString{String: id, Valid: s.groupID != ""},
		Name:           name,
		FileCount:      int64(len(infos)),
		ManifestSha256: manifestDigest(kind, name, infos),
	})
	if err != nil {
		return err
	}
	for i, f := range files {
		if err := q.CreateShareFile(ctx, dbgen.CreateShareFileParams{
			ShareID: root, Path: f.Path, Data: f.Data, Sha256: infos[i].SHA256,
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
		rows, err := (shareScope{threadID: threadID}).manifests(ctx, q, "")
		if err != nil {
			return err
		}
		items = make([]sharing.Manifest, len(rows))
		for i, m := range rows {
			items[i] = m.direct(threadID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s shareScope) manifests(ctx context.Context, q *dbgen.Queries, id string) ([]storedManifest, error) {
	rows, err := q.ShareManifestRows(ctx, dbgen.ShareManifestRowsParams{
		ThreadID: s.threadID, GroupID: s.groupID, JoinedAfter: s.joinedAfter, MessageID: id,
	})
	if err != nil {
		return nil, err
	}
	var items []storedManifest
	for i, row := range rows {
		if len(items) == 0 || items[len(items)-1].ID != row.ID {
			items = append(items, storedManifest{
				shareID: row.ShareID, ID: row.ID, From: address(row.Handle, row.SenderName), Kind: row.Attachment, Name: row.Name,
			})
		}
		m := &items[len(items)-1]
		m.Files = append(m.Files, sharing.FileInfo{Path: row.Path, Size: int(row.Size), SHA256: row.Sha256})
		if i+1 == len(rows) || rows[i+1].ID != row.ID {
			if int64(len(m.Files)) != row.FileCount || !s.valid(*m) ||
				manifestDigest(m.Kind, m.Name, m.Files) != row.ManifestSha256 {
				return nil, errStore
			}
		}
	}
	return items, nil
}

// Check the entire canonical tree. A removed snapshot is never a retry.
func (s shareScope) checkRetry(ctx context.Context, q *dbgen.Queries, id, name string, files []sharing.File) error {
	items, err := s.manifests(ctx, q, id)
	if err != nil {
		return err
	}
	if len(items) != 1 || items[0].Name != name || !slices.Equal(items[0].Files, fileInfos(files)) {
		return ErrDenied
	}
	return validateShareBytes(ctx, q, sql.NullInt64{Int64: items[0].shareID, Valid: true})
}

// Fetch checks the live grant and link anew for each exact file.
func (r *Registry) Fetch(ctx context.Context, readKey, threadID, id, path string) (sharing.Content, error) {
	var content sharing.Content
	err := r.write(ctx, func(q *dbgen.Queries) error {
		if err := authorizeShareRead(ctx, q, readKey, threadID); err != nil {
			return err
		}
		row, err := (shareScope{threadID: threadID}).fetch(ctx, q, id, path)
		if err != nil {
			return err
		}
		content = sharing.Content{ThreadID: threadID, ID: id, Path: path, Data: row.Data, SHA256: row.Sha256}
		return nil
	})
	if err != nil {
		return sharing.Content{}, err
	}
	return content, nil
}

// Check the complete manifest before returning a file from the snapshot.
func (s shareScope) fetch(ctx context.Context, q *dbgen.Queries, id, path string) (dbgen.FetchShareFileRow, error) {
	if id == "" || !sharing.ValidPath(path) {
		return dbgen.FetchShareFileRow{}, ErrDenied
	}
	items, err := s.manifests(ctx, q, id)
	if err != nil {
		return dbgen.FetchShareFileRow{}, err
	}
	if len(items) != 1 {
		return dbgen.FetchShareFileRow{}, ErrDenied
	}
	row, err := q.FetchShareFile(ctx, dbgen.FetchShareFileParams{
		ThreadID: s.threadID, GroupID: s.groupID, JoinedAfter: s.joinedAfter, MessageID: id, Path: path,
	})
	if err != nil {
		return dbgen.FetchShareFileRow{}, requiredRow(err)
	}
	if len(row.Data) > sharing.MaxBytes || sharing.Digest(row.Data) != row.Sha256 {
		return dbgen.FetchShareFileRow{}, errStore
	}
	if row.Data == nil {
		row.Data = []byte{}
	}
	return row, nil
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
