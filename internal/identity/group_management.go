package identity

import (
	"context"

	"agent-messenger/internal/identity/dbgen"
)

func (r *Registry) groupEvent(ctx context.Context, q *dbgen.Queries, kind, groupName, agentID string) error {
	agent, err := q.AgentByID(ctx, agentID)
	if err != nil {
		return err
	}
	return r.appendEvent(ctx, q, agent.OwnerID, Event{Kind: kind, AgentID: agent.ID, Name: agent.Name, Scope: groupName})
}

// ManageGroup applies one owner decision to a live group. The target is a
// member address for roster changes or a message ID for owner review.
func (r *Registry) ManageGroup(ctx context.Context, ownerToken, kind, groupID, target string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		g, err := q.LiveGroupByID(ctx, groupID)
		if err != nil {
			return requiredRow(err)
		}
		if g.OwnerID != owner.ID {
			return ErrDenied
		}
		if g.State == "pending" {
			if target != "" {
				return ErrDenied
			}
			switch kind {
			case "approveGroup":
				if _, err := runningRoom(ctx, q, "group", groupID); err != nil {
					return err
				}
				if err := rotateAudience(ctx, q, g.ID); err != nil {
					return err
				}
				return r.groupEvent(ctx, q, "group_approved", g.Name, g.ProposerID)
			case "declineGroup":
				return r.endGroup(ctx, q, g.ID, g.Name, g.ProposerID, g.State)
			}
			return ErrDenied
		}
		switch kind {
		case "closeGroup":
			if target != "" {
				return ErrDenied
			}
			return r.endGroup(ctx, q, g.ID, g.Name, g.ProposerID, g.State)
		case "addMember", "removeMember":
			peer, err := q.GroupPeer(ctx, dbgen.GroupPeerParams{OwnerID: owner.ID, Project: g.Project, Address: target})
			if err != nil {
				return requiredRow(err)
			}
			if kind == "removeMember" {
				return r.removeGroupMember(ctx, q, g.ID, g.Name, g.ProposerID, peer.ID)
			}
			if g.Members >= 8 {
				return ErrDenied
			}
			n, err := q.JoinGroup(ctx, dbgen.JoinGroupParams{GroupID: g.ID, AgentID: peer.ID, JoinedAfter: g.Posts})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrDenied
			}
			if err := rotateAudience(ctx, q, g.ID); err != nil {
				return err
			}
			return r.groupEvent(ctx, q, "group_joined", g.Name, peer.ID)
		case "markGroupRead", "unshareGroup":
			post, err := q.GroupPost(ctx, dbgen.GroupPostParams{GroupID: g.ID, ID: target})
			if err != nil {
				return requiredRow(err)
			}
			if kind == "unshareGroup" {
				return r.withdrawGroupShare(ctx, q, g.Name, post.ID, post.SenderID, post.Attachment)
			}
			if post.Position <= g.OwnerRead {
				return nil
			}
			if err := q.MarkGroupRead(ctx, dbgen.MarkGroupReadParams{ID: g.ID, OwnerRead: post.Position}); err != nil {
				return err
			}
			return r.groupEvent(ctx, q, "group_read", g.Name, post.SenderID)
		default:
			return ErrDenied
		}
	})
}

func rotateAudience(ctx context.Context, q *dbgen.Queries, id string) error {
	return q.SetGroupState(ctx, dbgen.SetGroupStateParams{ID: id, State: "active", Audience: newID()})
}

func (r *Registry) endGroup(ctx context.Context, q *dbgen.Queries, id, name, proposer, state string) error {
	if err := r.removeGroupShares(ctx, q, id, name, ""); err != nil {
		return err
	}
	if err := q.SetGroupState(ctx, dbgen.SetGroupStateParams{ID: id, State: "closed"}); err != nil {
		return err
	}
	kind := "group_closed"
	if state == "pending" {
		kind = "group_declined"
	}
	return r.groupEvent(ctx, q, kind, name, proposer)
}

func (r *Registry) removeGroupMember(ctx context.Context, q *dbgen.Queries, id, name, proposer, member string) error {
	n, err := q.LeaveGroup(ctx, dbgen.LeaveGroupParams{GroupID: id, AgentID: member})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDenied
	}
	if err := r.removeGroupShares(ctx, q, id, name, member); err != nil {
		return err
	}
	if err := r.groupEvent(ctx, q, "group_removed", name, member); err != nil {
		return err
	}
	remaining, err := q.GroupSize(ctx, id)
	if err != nil {
		return err
	}
	if remaining < 2 {
		return r.endGroup(ctx, q, id, name, proposer, "active")
	}
	return rotateAudience(ctx, q, id)
}

// A revoked send grant withdraws uploads and outgoing proposals. A disabled terminal
// also invalidates incoming proposals and leaves all its active rosters.
func (r *Registry) cancelAgentGroups(ctx context.Context, q *dbgen.Queries, agentID string, disabled bool) error {
	groups, err := q.OpenGroupsForAgent(ctx, agentID)
	if err != nil {
		return err
	}
	for _, g := range groups {
		if g.State == "pending" && (disabled || g.ProposerID == agentID) {
			if err := r.endGroup(ctx, q, g.ID, g.Name, g.ProposerID, g.State); err != nil {
				return err
			}
		} else if disabled && g.State == "active" {
			if err := r.removeGroupMember(ctx, q, g.ID, g.Name, g.ProposerID, agentID); err != nil {
				return err
			}
		} else if g.State == "active" {
			if err := r.removeGroupShares(ctx, q, g.ID, g.Name, agentID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Registry) closeProjectGroups(ctx context.Context, q *dbgen.Queries, ownerID, project string) error {
	groups, err := q.OpenGroupsForProject(ctx, dbgen.OpenGroupsForProjectParams{OwnerID: ownerID, Project: project})
	if err != nil {
		return err
	}
	for _, g := range groups {
		if err := r.endGroup(ctx, q, g.ID, g.Name, g.ProposerID, g.State); err != nil {
			return err
		}
	}
	return nil
}
