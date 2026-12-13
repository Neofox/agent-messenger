package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/clientid"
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
	if !clientapi.ValidName(name) || strings.HasPrefix(name, "guest-") {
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

func requireDemo(ctx context.Context, q *dbgen.Queries) error {
	marked, err := q.HasProfile(ctx)
	if err != nil {
		return err
	}
	if marked != 0 {
		return ErrDenied
	}
	return nil
}

// Claim consumes a demo invitation and enrolls a pending simulated agent.
func (r *Registry) Claim(ctx context.Context, invitation string) (Agent, Keys, error) {
	keys := Keys{Read: newToken(), Send: newToken(), Listen: newToken()}
	var agent Agent
	err := r.write(ctx, func(q *dbgen.Queries) error {
		if err := requireDemo(ctx, q); err != nil {
			return err
		}
		var err error
		agent, err = r.enroll(ctx, q, invitation, newID(), nil, map[string][]byte{
			"read": tokenDigest(keys.Read), "send": tokenDigest(keys.Send), "listen": tokenDigest(keys.Listen),
		})
		return err
	})
	if err != nil {
		return Agent{}, Keys{}, err
	}
	return agent, keys, nil
}

// enroll runs inside the claim transaction. Only simulated claims omit the address check.
func (r *Registry) enroll(ctx context.Context, q *dbgen.Queries, invitation, id string, expected *string, digests map[string][]byte) (Agent, error) {
	invite, err := q.ConsumeInvitation(ctx, dbgen.ConsumeInvitationParams{
		TokenDigest: tokenDigest(invitation), NowNs: r.now().UnixNano(),
	})
	if err != nil {
		return Agent{}, requiredRow(err)
	}
	handle, err := q.OwnerHandle(ctx, invite.OwnerID)
	if err != nil {
		return Agent{}, err
	}
	agent := Agent{ID: id, OwnerID: invite.OwnerID, Address: address(handle, invite.Name)}
	if expected != nil && agent.Address != *expected {
		return Agent{}, ErrDenied
	}
	if err := q.CreateAgent(ctx, dbgen.CreateAgentParams{
		ID: agent.ID, OwnerID: agent.OwnerID, Name: invite.Name,
	}); err != nil {
		return Agent{}, err
	}
	for scope, digest := range digests {
		if err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
			AgentID: agent.ID, Scope: scope, TokenDigest: digest,
		}); err != nil {
			return Agent{}, err
		}
	}
	return agent, r.appendEvent(ctx, q, agent.OwnerID, Event{Kind: "claimed", AgentID: agent.ID, Name: invite.Name})
}

// Approve activates a pending simulated agent, never a terminal.
func (r *Registry) Approve(ctx context.Context, ownerToken, agentID string) error {
	if clientid.Valid(agentID) {
		return ErrDenied
	}
	return r.approve(ctx, ownerToken, agentID, "")
}

// ApproveClient binds a terminal to its owner's chosen project exactly once.
func (r *Registry) ApproveClient(ctx context.Context, ownerToken, agentID, project string) error {
	if !clientid.Valid(agentID) || !clientapi.ValidName(project) {
		return ErrDenied
	}
	return r.approve(ctx, ownerToken, agentID, project)
}

func (r *Registry) approve(ctx context.Context, ownerToken, agentID, project string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		if project == "" {
			if err := requireDemo(ctx, q); err != nil {
				return err
			}
		}
		name, err := q.ApproveAgent(ctx, dbgen.ApproveAgentParams{OwnerID: owner.ID, ID: agentID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		if project != "" {
			if err := q.EnsureProject(ctx, dbgen.EnsureProjectParams{OwnerID: owner.ID, Name: project}); err != nil {
				return err
			}
			if err := q.AssignProject(ctx, dbgen.AssignProjectParams{OwnerID: owner.ID, AgentID: agentID, Project: project}); err != nil {
				return err
			}
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: "approved", AgentID: agentID, Name: name, Scope: project})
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
