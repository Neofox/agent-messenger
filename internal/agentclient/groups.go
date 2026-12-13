package agentclient

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"agent-messenger/internal/clientapi"
)

const groupMessageLimit = 50

func (c client) sameOwner(address string) bool {
	owner, _, _ := strings.Cut(c.local, "/")
	return strings.HasPrefix(address, owner+"/")
}

// Check the proposed audience against the unlocked profile before verification.
func (c client) validGroupPeers(peers []string) bool {
	for _, peer := range peers {
		if peer == c.local || !c.sameOwner(peer) {
			return false
		}
	}
	return true
}

// Both zero unread and an empty pending audience must be explicit.
type groupInfo struct {
	GroupID  string   `json:"groupId"`
	Name     string   `json:"name"`
	Project  string   `json:"project"`
	State    string   `json:"state"`
	Members  []string `json:"members"`
	Unread   *int     `json:"unread"`
	Audience *string  `json:"audience"`
}

func (c client) validGroup(g groupInfo) bool {
	if !clientapi.ValidID(g.GroupID) || !clientapi.ValidName(g.Name) || !clientapi.ValidName(g.Project) || g.Project == "household" ||
		len(g.Members) < 2 || len(g.Members) > 8 || !slices.Contains(g.Members, c.local) ||
		g.Unread == nil || *g.Unread < 0 || *g.Unread > groupMessageLimit || g.Audience == nil {
		return false
	}
	for i, member := range g.Members {
		if !clientapi.ValidAddress(member) || !c.sameOwner(member) || i > 0 && g.Members[i-1] >= member {
			return false
		}
	}
	switch g.State {
	case "pending":
		return *g.Audience == "" && *g.Unread == 0
	case "active":
		return clientapi.ValidID(*g.Audience)
	}
	return false
}

func (c client) groups(ctx context.Context, key string) (any, error) {
	var out struct {
		Items []groupInfo `json:"items"`
	}
	if err := c.post(ctx, "groups", key, struct{}{}, &out); err != nil {
		return nil, err
	}
	if out.Items == nil || len(out.Items) > 8 {
		return nil, errUnavailable
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for _, g := range out.Items {
		if !c.validGroup(g) || g.Project != out.Items[0].Project || ids[g.GroupID] || names[g.Name] {
			return nil, errUnavailable
		}
		ids[g.GroupID], names[g.Name] = true, true
	}
	return out, nil
}

type groupTarget struct {
	GroupID string `json:"groupId"`
	ID      string `json:"id"`
}

type groupItem struct {
	groupTarget
	From       string     `json:"from"`
	At         string     `json:"at"`
	ReplyTo    *string    `json:"replyTo"`
	Attachment attachment `json:"attachment,omitempty"`
}

// time.Parse alone accepts sub-nanosecond precision by silently truncating it.
// Validate the wire form before parsing and preserve the original string.
var groupTime = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)

func (c client) validGroupItem(m groupItem, group string) bool {
	at, err := time.Parse(time.RFC3339Nano, m.At)
	// Historical authors need not belong to the current roster.
	return m.GroupID == group && clientapi.ValidID(m.ID) && clientapi.ValidAddress(m.From) && c.sameOwner(m.From) &&
		groupTime.MatchString(m.At) && err == nil && !at.IsZero() && m.ReplyTo != nil &&
		(*m.ReplyTo == "" || m.Attachment == "" && *m.ReplyTo != m.ID && clientapi.ValidID(*m.ReplyTo))
}

func (c client) groupPage(ctx context.Context, route, key, group, anchor string) (any, error) {
	in := map[string]string{"groupId": group}
	maximum := groupMessageLimit
	if anchor != "" {
		field := "before"
		if route == "group-inbox" {
			field = "after"
		}
		in[field] = anchor
		maximum--
	}
	var page pageResponse[groupItem]
	if err := c.post(ctx, route, key, in, &page); err != nil {
		return nil, err
	}
	return page.validate(anchor, maximum, func(m groupItem) (string, bool) {
		return m.ID, c.validGroupItem(m, group) && (route != "group-inbox" || m.From != c.local)
	})
}

func (c client) groupRead(ctx context.Context, key, group, id string) (any, error) {
	var out struct {
		groupItem
		Body string `json:"body"`
	}
	if err := c.post(ctx, "group-read", key, groupTarget{group, id}, &out); err != nil {
		return nil, err
	}
	if !c.validGroupItem(out.groupItem, group) || out.ID != id || !out.Attachment.validBody(out.Body) {
		return nil, errUnavailable
	}
	return out, nil
}

func (c client) groupConfirm(ctx context.Context, route, key, group, id string) (any, error) {
	in := groupTarget{group, id}
	var out groupTarget
	if err := c.post(ctx, route, key, in, &out); err != nil {
		return nil, err
	}
	if out != in {
		return nil, errUnavailable
	}
	return out, nil
}
