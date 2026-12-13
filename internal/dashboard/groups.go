package dashboard

import (
	"context"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity"
	"agent-messenger/internal/sharing"
)

// Distinct request shapes prevent accepting a cursor, audience or recipient on
// an operation that would ignore it.
type groupCommand struct {
	upload sharing.GroupUpload
	shares struct {
		GroupID string `json:"groupId"`
	}
	fetch struct {
		GroupID string `json:"groupId"`
		ID      string `json:"id"`
		Path    string `json:"path"`
	}
	start clientapi.GroupProposal
	post  struct {
		GroupID  string `json:"groupId"`
		Audience string `json:"audience"`
		Key      string `json:"key"`
		Body     string `json:"body"`
		ReplyTo  string `json:"replyTo"`
	}
	inbox struct {
		GroupID string `json:"groupId"`
		After   string `json:"after"`
	}
	history struct {
		GroupID string `json:"groupId"`
		Before  string `json:"before"`
	}
	target struct {
		GroupID string `json:"groupId"`
		ID      string `json:"id"`
	}
}

func (g *groupCommand) decode(route string, decode func(any) bool) bool {
	switch route {
	case "group-start":
		return decode(&g.start) && g.start.Valid()
	case "group-send":
		return decode(&g.post) && clientapi.ValidID(g.post.GroupID) && clientapi.ValidID(g.post.Audience) && clientapi.ValidMessage(g.post.Key, g.post.Body) && (g.post.ReplyTo == "" || clientapi.ValidID(g.post.ReplyTo))
	case "group-inbox":
		return decode(&g.inbox) && clientapi.ValidID(g.inbox.GroupID) && (g.inbox.After == "" || clientapi.ValidID(g.inbox.After))
	case "group-history":
		return decode(&g.history) && clientapi.ValidID(g.history.GroupID) && (g.history.Before == "" || clientapi.ValidID(g.history.Before))
	case "group-shares":
		return decode(&g.shares) && clientapi.ValidID(g.shares.GroupID)
	case "group-fetch":
		return decode(&g.fetch) && clientapi.ValidID(g.fetch.GroupID) && clientapi.ValidID(g.fetch.ID) && sharing.ValidPath(g.fetch.Path)
	case "group-read", "group-ack", "group-unshare":
		return decode(&g.target) && clientapi.ValidID(g.target.GroupID) && clientapi.ValidID(g.target.ID)
	}
	return false
}

type groupRoster struct {
	GroupID  string   `json:"groupId"`
	Name     string   `json:"name"`
	Project  string   `json:"project"`
	State    string   `json:"state"`
	Audience string   `json:"audience"`
	Members  []string `json:"members"`
	Unread   int      `json:"unread"`
}

type groupEntry struct {
	GroupID    string    `json:"groupId"`
	ID         string    `json:"id"`
	From       string    `json:"from"`
	ReplyTo    string    `json:"replyTo"`
	At         time.Time `json:"at"`
	Attachment string    `json:"attachment,omitempty"`
}

type groupMessage struct {
	Expired bool `json:"expired,omitzero"`
	groupEntry
	Body string `json:"body"`
}

func projectGroupMessage(m identity.GroupMessage) groupMessage {
	return groupMessage{groupEntry: groupEntry(m.GroupItem), Body: m.Body, Expired: m.Body == ""}
}

func (s *Service) runGroup(ctx context.Context, token, route string, g groupCommand) (any, error) {
	switch route {
	case "groups":
		groups, err := s.registry.ClientGroups(ctx, token)
		if err != nil {
			return nil, err
		}
		items := make([]groupRoster, len(groups))
		for i, v := range groups {
			items[i] = groupRoster(v)
		}
		return map[string][]groupRoster{"items": items}, nil
	case "group-start":
		id, err := s.registry.GroupStart(ctx, token, g.start.Name, g.start.Key, g.start.Peers)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "group-send":
		p := g.post
		id, err := s.registry.GroupSend(ctx, token, p.GroupID, p.Audience, p.Key, p.Body, p.ReplyTo)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "group-inbox", "group-history":
		var page identity.GroupPage
		var err error
		if route == "group-inbox" {
			page, err = s.registry.GroupInbox(ctx, token, g.inbox.GroupID, g.inbox.After)
		} else {
			page, err = s.registry.GroupHistory(ctx, token, g.history.GroupID, g.history.Before)
		}
		if err != nil {
			return nil, err
		}
		items := make([]groupEntry, len(page.Items))
		for i, row := range page.Items {
			items[i] = groupEntry(row)
		}
		return clientPage[groupEntry]{items, page.Remaining, page.Next}, nil
	case "group-read":
		m, err := s.registry.GroupRead(ctx, token, g.target.GroupID, g.target.ID)
		if err != nil {
			return nil, err
		}
		return projectGroupMessage(m), nil
	case "group-share":
		id, err := s.registry.GroupShare(ctx, token, g.upload)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "group-shares":
		items, err := s.registry.GroupShares(ctx, token, g.shares.GroupID)
		if err != nil {
			return nil, err
		}
		return map[string][]sharing.GroupManifest{"items": items}, nil
	case "group-fetch":
		return s.registry.GroupFetch(ctx, token, g.fetch.GroupID, g.fetch.ID, g.fetch.Path)
	case "group-unshare":
		if err := s.registry.GroupUnshare(ctx, token, g.target.GroupID, g.target.ID); err != nil {
			return nil, err
		}
		return g.target, nil
	case "group-ack":
		if err := s.registry.GroupAck(ctx, token, g.target.GroupID, g.target.ID); err != nil {
			return nil, err
		}
		return g.target, nil
	}
	return nil, identity.ErrDenied
}

// Owner review deliberately omits the audience value used to send posts.
type ownerGroup struct {
	GroupID     string         `json:"groupId"`
	Name        string         `json:"name"`
	Project     string         `json:"project"`
	State       string         `json:"state"`
	Proposer    string         `json:"proposer"`
	Members     []string       `json:"members"`
	Messages    []groupMessage `json:"messages"`
	OwnerUnread int            `json:"ownerUnread"`
	AgentUnread int            `json:"agentUnread"`
}

func (s *Service) ownerGroups(ctx context.Context, token string) ([]ownerGroup, error) {
	groups, err := s.registry.OwnerGroups(ctx, token)
	if err != nil {
		return nil, err
	}
	out := make([]ownerGroup, len(groups))
	for i, g := range groups {
		messages := make([]groupMessage, len(g.Messages))
		for j, m := range g.Messages {
			messages[j] = projectGroupMessage(m)
		}
		out[i] = ownerGroup{GroupID: g.GroupID, Name: g.Name, Project: g.Project, State: g.State, Proposer: g.Proposer,
			Members: g.Members, Messages: messages, OwnerUnread: g.OwnerUnread, AgentUnread: g.AgentUnread}
	}
	return out, nil
}

func (a Action) validGroupAction() bool {
	if !clientapi.ValidID(a.GroupID) || a.Name != "" || a.Project != "" || a.AgentID != "" || a.Scope != "" || a.ThreadID != "" || a.Key != "" || a.Body != "" || a.ReplyTo != "" {
		return false
	}
	switch a.Kind {
	case "approveGroup", "declineGroup", "closeGroup":
		return a.Member == "" && a.MessageID == ""
	case "addMember", "removeMember":
		return clientapi.ValidAddress(a.Member) && a.MessageID == ""
	case "markGroupRead", "unshareGroup":
		return a.Member == "" && clientapi.ValidID(a.MessageID)
	}
	return false
}
