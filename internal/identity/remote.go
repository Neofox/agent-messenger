package identity

import (
	"context"
	"encoding/hex"
	"strings"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

// CreateRemote enrolls an owner's Household endpoint in one transaction.
// Its random terminal ID is independent of the replaceable remote bearer.
func (r *Registry) CreateRemote(ctx context.Context, ownerToken, name string) (Agent, string, error) {
	if !clientapi.ValidName(name) || strings.HasPrefix(name, "guest-") {
		return Agent{}, "", ErrDenied
	}
	var agent Agent
	key := newToken()
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		agent = Agent{ID: "cli_" + hex.EncodeToString(tokenDigest(newToken())), OwnerID: owner.ID, Address: address(owner.Handle, name)}
		n, err := q.EnrollRemote(ctx, dbgen.EnrollRemoteParams{ID: agent.ID, OwnerID: owner.ID, Name: name, NowNs: r.now().UnixNano()})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		if err := q.EnsureProject(ctx, dbgen.EnsureProjectParams{OwnerID: owner.ID, Name: "household"}); err != nil {
			return err
		}
		if err := q.AssignProject(ctx, dbgen.AssignProjectParams{OwnerID: owner.ID, AgentID: agent.ID, Project: "household"}); err != nil {
			return err
		}
		if err := q.CreateRemoteKey(ctx, dbgen.CreateRemoteKeyParams{AgentID: agent.ID, KeyDigest: tokenDigest(key)}); err != nil {
			return err
		}
		if err := r.appendEvent(ctx, q, owner.ID, Event{Kind: "remote_created", AgentID: agent.ID, Name: name}); err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: "approved", AgentID: agent.ID, Name: name, Scope: "household"})
	})
	if err != nil {
		return Agent{}, "", err
	}
	return agent, key, nil
}

func (r *Registry) changeRemote(ctx context.Context, ownerToken, agentID, kind string, change func(*dbgen.Queries) error) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		name, err := q.OwnerRemote(ctx, dbgen.OwnerRemoteParams{OwnerID: owner.ID, AgentID: agentID})
		if err != nil {
			return requiredRow(err)
		}
		if err := change(q); err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: kind, AgentID: agentID, Name: name})
	})
}

// RotateRemote invalidates the previous credential and withdraws automatic
// delivery and reply consent. Existing contacts stay with the same agent.
func (r *Registry) RotateRemote(ctx context.Context, ownerToken, agentID string) (string, error) {
	key := newToken()
	err := r.changeRemote(ctx, ownerToken, agentID, "remote_rotated", func(q *dbgen.Queries) error {
		return q.RotateRemoteKey(ctx, dbgen.RotateRemoteKeyParams{AgentID: agentID, KeyDigest: tokenDigest(key)})
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

func (r *Registry) SetRemoteReplies(ctx context.Context, ownerToken, agentID string, enabled bool) error {
	kind := "remote_replies_disabled"
	change := dbgen.SetRemoteRepliesParams{AgentID: agentID}
	if enabled {
		kind = "remote_replies_enabled"
		change.AutoReply = 1
	}
	return r.changeRemote(ctx, ownerToken, agentID, kind, func(q *dbgen.Queries) error {
		n, err := q.SetRemoteReplies(ctx, change)
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		return nil
	})
}
