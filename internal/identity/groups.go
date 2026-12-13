package identity

import (
	"context"
	"slices"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

// ClientGroup lists the terminal's current roster. Pending groups have no audience.
type ClientGroup struct {
	GroupID, Name, Project, State, Audience string
	Members                                 []string
	Unread                                  int
}

// GroupItem is visible metadata for one post.
type GroupItem struct {
	GroupID, ID, From, ReplyTo string
	At                         time.Time
	Attachment                 string
}

type GroupPage struct {
	Items     []GroupItem
	Remaining int
	Next      string
}

type GroupMessage struct {
	GroupItem
	Body string
}

// OwnerGroup includes the full history and independent review and delivery counts.
type OwnerGroup struct {
	GroupID, Name, Project, State, Proposer string
	Members                                 []string
	Messages                                []GroupMessage
	OwnerUnread, AgentUnread                int
}

// GroupStart proposes an exact private roster, reserving the sender's key
// without creating a direct link or releasing any message.
func (r *Registry) GroupStart(ctx context.Context, sendKey, name, key string, peers []string) (string, error) {
	if !clientapi.ValidName(name) || !clientapi.ValidRetryKey(key) || len(peers) < 1 || len(peers) > 7 {
		return "", ErrDenied
	}
	peers = slices.Clone(peers)
	slices.Sort(peers)
	if len(slices.Compact(peers)) != len(peers) {
		return "", ErrDenied
	}

	var id string
	err := r.write(ctx, func(q *dbgen.Queries) error {
		sender, err := activeClient(ctx, q, sendKey, "send")
		if err != nil {
			return err
		}
		from, err := q.GroupTerminal(ctx, sender)
		if err != nil {
			return requiredRow(err)
		}
		id, err = senderRetry(ctx, q, sender, key, "start")
		if err != nil {
			return err
		}
		if id != "" {
			return checkGroupStart(ctx, q, id, sender, name, peers)
		}

		capacity, err := q.ProjectGroupCapacity(ctx, dbgen.ProjectGroupCapacityParams{OwnerID: from.OwnerID, Project: from.Project, Name: name})
		if err != nil {
			return err
		}
		if capacity.Taken != 0 || capacity.Occupied >= 8 {
			return ErrDenied
		}
		members := []string{sender}
		for _, addr := range peers {
			peer, err := q.GroupPeer(ctx, dbgen.GroupPeerParams{OwnerID: from.OwnerID, Project: from.Project, Address: addr})
			if err != nil {
				return requiredRow(err)
			}
			if peer.ID == sender {
				return ErrDenied
			}
			members = append(members, peer.ID)
		}

		id = newID()
		now := r.now().UnixNano()
		if err := allowSender(ctx, q, sender, now, false); err != nil {
			return err
		}
		if err := q.CreateGroup(ctx, dbgen.CreateGroupParams{
			ID: id, OwnerID: from.OwnerID, Project: from.Project, Name: name, ProposerID: sender, RequestKey: key, ProposedNs: now,
		}); err != nil {
			return err
		}
		for _, agent := range members {
			if _, err := q.JoinGroup(ctx, dbgen.JoinGroupParams{GroupID: id, AgentID: agent, Original: true}); err != nil {
				return err
			}
		}
		if _, err := runningRoom(ctx, q, "group", id); err != nil {
			return err
		}
		return r.groupEvent(ctx, q, "group_proposed", name, sender)
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// A retry compares the original peers, but requires current access even
// when the requester is the proposer.
func checkGroupStart(ctx context.Context, q *dbgen.Queries, id, sender, name string, peers []string) error {
	g, err := q.LiveGroupByID(ctx, id)
	if err != nil {
		return requiredRow(err)
	}
	if g.Name != name || g.ProposerID != sender {
		return ErrDenied
	}
	if _, err := q.GroupMembership(ctx, dbgen.GroupMembershipParams{GroupID: id, AgentID: sender}); err != nil {
		return requiredRow(err)
	}
	original, err := q.OriginalGroupPeers(ctx, dbgen.OriginalGroupPeersParams{GroupID: id, AgentID: sender})
	if err != nil {
		return err
	}
	if !slices.Equal(original, peers) {
		return ErrDenied
	}
	return nil
}

func groupRoster(ctx context.Context, q *dbgen.Queries, id, viewer string) ([]string, int, error) {
	roster, err := q.GroupRoster(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	members := make([]string, len(roster))
	unread := 0
	for i, m := range roster {
		members[i] = m.Address
		if viewer == "" || m.ID == viewer {
			unread += int(m.Unread)
		}
	}
	return members, unread, nil
}

// ClientGroups lists active memberships and only the caller's proposals.
func (r *Registry) ClientGroups(ctx context.Context, readKey string) ([]ClientGroup, error) {
	var result []ClientGroup
	err := r.write(ctx, func(q *dbgen.Queries) error {
		client, err := activeClient(ctx, q, readKey, "read")
		if err != nil {
			return err
		}
		groups, err := q.ClientGroupList(ctx, client)
		if err != nil {
			return err
		}
		result = make([]ClientGroup, 0, len(groups))
		for _, g := range groups {
			members, unread, err := groupRoster(ctx, q, g.ID, client)
			if err != nil {
				return err
			}
			result = append(result, ClientGroup{GroupID: g.ID, Name: g.Name, Project: g.Project, State: g.State, Audience: g.Audience, Members: members, Unread: unread})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// OwnerGroups shows one owner's live groups with posts in commit order.
func (r *Registry) OwnerGroups(ctx context.Context, ownerToken string) ([]OwnerGroup, error) {
	var result []OwnerGroup
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		groups, err := q.OwnerGroupList(ctx, owner.ID)
		if err != nil {
			return err
		}
		result = make([]OwnerGroup, 0, len(groups))
		for _, g := range groups {
			members, unread, err := groupRoster(ctx, q, g.ID, "")
			if err != nil {
				return err
			}
			rows, err := q.GroupEntries(ctx, dbgen.GroupEntriesParams{GroupID: g.ID, IncludeBody: 1, IncludeExpired: 1})
			if err != nil {
				return err
			}
			messages := make([]GroupMessage, len(rows))
			ownerUnread := 0
			for i, row := range rows {
				messages[i] = groupMessage(g, row)
				if row.Position > g.OwnerRead && row.Body != "" {
					ownerUnread++
				}
			}
			result = append(result, OwnerGroup{
				GroupID: g.ID, Name: g.Name, Project: g.Project, State: g.State, Proposer: address(g.Handle, g.ProposerName),
				Members: members, Messages: messages, OwnerUnread: ownerUnread, AgentUnread: unread,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
