package agentclient

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"unicode/utf8"

	"agent-messenger/internal/sharing"
)

// MCP accepts only supplied text. A path labels the bytes in a snapshot
// and never instructs the adapter to open a local file.
type inlineSnapshot struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Files []struct {
		Path string  `json:"path"`
		Text *string `json:"text"`
	} `json:"files"`
}

func (in inlineSnapshot) files() []sharing.File {
	if len(in.Files) > sharing.MaxFiles {
		return nil
	}
	files := make([]sharing.File, 0, len(in.Files))
	for _, file := range in.Files {
		if file.Text == nil {
			return nil
		}
		files = append(files, sharing.File{Path: file.Path, Data: []byte(*file.Text)})
	}
	slices.SortFunc(files, func(a, b sharing.File) int { return strings.Compare(a.Path, b.Path) })
	return files
}

func inlineUpload(route string, arguments []byte) (any, error) {
	if route == "group-share" {
		var in struct {
			GroupID  string `json:"groupId"`
			Audience string `json:"audience"`
			inlineSnapshot
		}
		if json.Unmarshal(arguments, &in, json.RejectUnknownMembers(true)) != nil {
			return nil, errInput
		}
		u := sharing.GroupUpload{GroupID: in.GroupID, Audience: in.Audience, Key: in.Key, Kind: in.Kind, Name: in.Name, Files: in.files()}
		if !sharing.ValidGroupUpload(u) {
			return nil, errInput
		}
		return u, nil
	}
	var in struct {
		ThreadID string `json:"threadId"`
		inlineSnapshot
	}
	if json.Unmarshal(arguments, &in, json.RejectUnknownMembers(true)) != nil {
		return nil, errInput
	}
	u := sharing.Upload{ThreadID: in.ThreadID, Key: in.Key, Kind: in.Kind, Name: in.Name, Files: in.files()}
	if !sharing.ValidUpload(u) {
		return nil, errInput
	}
	return u, nil
}

type sharePage[T any] struct {
	Items []T `json:"items"`
}

func (c client) shares(ctx context.Context, key, thread string) (any, error) {
	items, err := c.manifests(ctx, key, thread)
	if err != nil {
		return nil, err
	}
	return sharePage[sharing.Manifest]{Items: items}, nil
}

func (c client) manifests(ctx context.Context, key, thread string) ([]sharing.Manifest, error) {
	var out sharePage[sharing.Manifest]
	if err := c.post(ctx, "shares", key, map[string]string{"threadId": thread}, &out); err != nil {
		return nil, err
	}
	if out.Items == nil || len(out.Items) > sharing.MaxShares {
		return nil, errUnavailable
	}
	seen := make(map[string]bool)
	peer := ""
	for _, item := range out.Items {
		if !sharing.ValidManifest(item) || item.ThreadID != thread || seen[item.ID] {
			return nil, errUnavailable
		}
		seen[item.ID] = true
		if item.From != c.local {
			if !c.validPeer(item.From) || peer != "" && peer != item.From {
				return nil, errUnavailable
			}
			peer = item.From
		}
	}
	return out.Items, nil
}

func (c client) fetch(ctx context.Context, key, thread, id, path string) (sharing.Content, error) {
	in := map[string]string{"threadId": thread, "id": id, "path": path}
	var out sharing.Content
	if err := c.post(ctx, "fetch", key, in, &out); err != nil {
		return sharing.Content{}, err
	}
	// Content.UnmarshalJSON checks canonical base64, decoded size and hash.
	if out.ThreadID != thread || out.ID != id || out.Path != path {
		return sharing.Content{}, errUnavailable
	}
	return out, nil
}

func (c client) inlineFetch(ctx context.Context, key, thread, id, path string) (any, error) {
	out, err := c.fetch(ctx, key, thread, id, path)
	if err != nil {
		return nil, err
	}
	if utf8.Valid(out.Data) {
		return map[string]string{
			"threadId": thread, "id": id, "path": path, "sha256": out.SHA256, "text": string(out.Data),
		}, nil
	}
	return out, nil
}

func (c client) groupShares(ctx context.Context, key, group string) (any, error) {
	items, err := c.groupManifests(ctx, key, group)
	if err != nil {
		return nil, err
	}
	return sharePage[sharing.GroupManifest]{Items: items}, nil
}

func (c client) groupManifests(ctx context.Context, key, group string) ([]sharing.GroupManifest, error) {
	var out sharePage[sharing.GroupManifest]
	if err := c.post(ctx, "group-shares", key, map[string]string{"groupId": group}, &out); err != nil {
		return nil, err
	}
	if out.Items == nil || len(out.Items) > sharing.MaxShares {
		return nil, errUnavailable
	}
	seen := make(map[string]bool)
	for _, item := range out.Items {
		if !sharing.ValidGroupManifest(item) || item.GroupID != group || !c.sameOwner(item.From) || seen[item.ID] {
			return nil, errUnavailable
		}
		seen[item.ID] = true
	}
	return out.Items, nil
}

func (c client) groupFetch(ctx context.Context, key, group, id, path string) (sharing.GroupContent, error) {
	in := map[string]string{"groupId": group, "id": id, "path": path}
	var out sharing.GroupContent
	if err := c.post(ctx, "group-fetch", key, in, &out); err != nil {
		return sharing.GroupContent{}, err
	}
	if out.GroupID != group || out.ID != id || out.Path != path {
		return sharing.GroupContent{}, errUnavailable
	}
	return out, nil
}

func (c client) inlineGroupFetch(ctx context.Context, key, group, id, path string) (any, error) {
	out, err := c.groupFetch(ctx, key, group, id, path)
	if err != nil {
		return nil, err
	}
	if utf8.Valid(out.Data) {
		return map[string]string{
			"groupId": group, "id": id, "path": path, "sha256": out.SHA256, "text": string(out.Data),
		}, nil
	}
	return out, nil
}
