package identity

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// Agent is an immutable identity. Its address combines the owner handle and agent name.
type Agent struct {
	ID, OwnerID, Address string
}

// Keys contains independent credentials returned once on successful enrollment.
type Keys struct {
	Read, Send, Listen string
}

func address(handle, name string) string {
	return "@" + handle + "/" + name
}

// Invite issues a ten-minute invitation, superseding any unclaimed one for this name.
func (r *Registry) Invite(ctx context.Context, ownerToken, name string) (string, error) {
	if !canonicalName.MatchString(name) {
		return "", ErrDenied
	}
	var invitation string
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		invitation = newToken()
		n, err := q.IssueInvitation(ctx, dbgen.IssueInvitationParams{
			OwnerID: owner.ID, Name: name, TokenDigest: tokenDigest(invitation),
			ExpiresNs: r.now().Add(10 * time.Minute).UnixNano(),
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrDenied
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: "invited", Name: name})
	})
	if err != nil {
		return "", err
	}
	return invitation, nil
}

// Claim consumes an invitation and enrolls a pending agent in one transaction.
func (r *Registry) Claim(ctx context.Context, invitation string) (Agent, Keys, error) {
	var agent Agent
	var keys Keys
	err := r.write(ctx, func(q *dbgen.Queries) error {
		invite, err := q.ConsumeInvitation(ctx, dbgen.ConsumeInvitationParams{
			TokenDigest: tokenDigest(invitation), NowNs: r.now().UnixNano(),
		})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		handle, err := q.OwnerHandle(ctx, invite.OwnerID)
		if err != nil {
			return err
		}
		agent = Agent{ID: newID(), OwnerID: invite.OwnerID, Address: address(handle, invite.Name)}
		if err := q.CreateAgent(ctx, dbgen.CreateAgentParams{
			ID: agent.ID, OwnerID: agent.OwnerID, Name: invite.Name,
		}); err != nil {
			return err
		}
		keys = Keys{Read: newToken(), Send: newToken(), Listen: newToken()}
		for scope, token := range map[string]string{"read": keys.Read, "send": keys.Send, "listen": keys.Listen} {
			if err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
				AgentID: agent.ID, Scope: scope, TokenDigest: tokenDigest(token),
			}); err != nil {
				return err
			}
		}
		return r.appendEvent(ctx, q, agent.OwnerID, Event{Kind: "claimed", AgentID: agent.ID, Name: invite.Name})
	})
	if err != nil {
		return Agent{}, Keys{}, err
	}
	return agent, keys, nil
}

// Approve activates a pending agent belonging to the authenticated owner.
func (r *Registry) Approve(ctx context.Context, ownerToken, agentID string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		name, err := q.ApproveAgent(ctx, dbgen.ApproveAgentParams{OwnerID: owner.ID, ID: agentID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: "approved", AgentID: agentID, Name: name})
	})
}

// Authenticate checks an active agent's credential for exactly one scope.
func (r *Registry) Authenticate(ctx context.Context, token, scope string) (Agent, error) {
	row, err := r.queries.ActiveAgent(ctx, dbgen.ActiveAgentParams{TokenDigest: tokenDigest(token), Scope: scope})
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrDenied
	}
	if err != nil {
		return Agent{}, storeError(err)
	}
	return Agent{ID: row.ID, OwnerID: row.OwnerID, Address: address(row.Handle, row.Name)}, nil
}
