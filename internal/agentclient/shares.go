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
func inlineUpload(arguments []byte) (sharing.Upload, error) {
	var in struct {
		ThreadID string `json:"threadId"`
		Key      string `json:"key"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Files    []struct {
			Path string  `json:"path"`
			Text *string `json:"text"`
		} `json:"files"`
	}
	if json.Unmarshal(arguments, &in, json.RejectUnknownMembers(true)) != nil || len(in.Files) > sharing.MaxFiles {
		return sharing.Upload{}, errInput
	}
	upload := sharing.Upload{ThreadID: in.ThreadID, Key: in.Key, Kind: in.Kind, Name: in.Name}
	for _, file := range in.Files {
		if file.Text == nil {
			return sharing.Upload{}, errInput
		}
		upload.Files = append(upload.Files, sharing.File{Path: file.Path, Data: []byte(*file.Text)})
	}
	slices.SortFunc(upload.Files, func(a, b sharing.File) int { return strings.Compare(a.Path, b.Path) })
	if !sharing.ValidUpload(upload) {
		return sharing.Upload{}, errInput
	}
	return upload, nil
}

type sharePage struct {
	Items []sharing.Manifest `json:"items"`
}

func (c client) shares(ctx context.Context, key, thread string) (any, error) {
	items, err := c.manifests(ctx, key, thread)
	if err != nil {
		return nil, err
	}
	return sharePage{Items: items}, nil
}

func (c client) manifests(ctx context.Context, key, thread string) ([]sharing.Manifest, error) {
	var out sharePage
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
