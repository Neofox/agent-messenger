package identity

import (
	"context"
	"database/sql"
	"errors"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

// Rotate issues a replacement for one active agent scope, even if previously revoked.
func (r *Registry) Rotate(ctx context.Context, ownerToken, agentID, scope string) (string, error) {
	var key string
	event := Event{Kind: "rotated", AgentID: agentID, Scope: scope}
	err := r.changeCredential(ctx, ownerToken, event, func(q *dbgen.Queries) error {
		key = newToken()
		return q.RotateCredential(ctx, dbgen.RotateCredentialParams{
			AgentID: agentID, Scope: scope, TokenDigest: tokenDigest(key),
		})
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

// Revoke removes one credential without changing the agent's other scopes.
func (r *Registry) Revoke(ctx context.Context, ownerToken, agentID, scope string) error {
	event := Event{Kind: "revoked", AgentID: agentID, Scope: scope}
	return r.changeCredential(ctx, ownerToken, event, func(q *dbgen.Queries) error {
		n, err := q.RevokeCredential(ctx, dbgen.RevokeCredentialParams{AgentID: agentID, Scope: scope})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrDenied
		}
		if scope == "send" {
			if err := r.cancelAgentGroups(ctx, q, agentID, false); err != nil {
				return err
			}
			return r.closeAgentPairs(ctx, q, agentID, false)
		}
		return nil
	})
}

func (r *Registry) changeCredential(ctx context.Context, ownerToken string, event Event, change func(*dbgen.Queries) error) error {
	if event.Scope != "read" && event.Scope != "send" && event.Scope != "listen" {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		event.Name, err = q.ActiveAgentName(ctx, dbgen.ActiveAgentNameParams{OwnerID: owner.ID, ID: event.AgentID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		if err := change(q); err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, event)
	})
}

// Disable permanently blocks a pending or active agent while reserving its address.
func (r *Registry) Disable(ctx context.Context, ownerToken, agentID string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		name, err := q.DisableAgent(ctx, dbgen.DisableAgentParams{OwnerID: owner.ID, ID: agentID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		if err := q.CancelGuestInvites(ctx, dbgen.CancelGuestInvitesParams{OwnerID: owner.ID, Host: agentID}); err != nil {
			return err
		}
		if err := r.cancelAgentGroups(ctx, q, agentID, true); err != nil {
			return err
		}
		if err := r.closeAgentPairs(ctx, q, agentID, true); err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: "disabled", AgentID: agentID, Name: name})
	})
}

// SetProjectPaused changes the state of an existing project owned by the caller.
func (r *Registry) SetProjectPaused(ctx context.Context, ownerToken, project string, paused bool) error {
	if !clientapi.ValidName(project) {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		change := dbgen.SetProjectPausedParams{OwnerID: owner.ID, Name: project}
		kind := "project_resumed"
		if paused {
			change.Paused = 1
			kind = "project_paused"
		}
		n, err := q.SetProjectPaused(ctx, change)
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		if paused {
			if project == "household" {
				if err := q.CancelGuestInvites(ctx, dbgen.CancelGuestInvitesParams{OwnerID: owner.ID, Host: ""}); err != nil {
					return err
				}
			}
			if err := r.closeProjectGroups(ctx, q, owner.ID, project); err != nil {
				return err
			}
			pairs, err := q.ProjectPairs(ctx, dbgen.ProjectPairsParams{OwnerID: owner.ID, Project: project})
			if err != nil {
				return err
			}
			for _, pair := range pairs {
				if err := r.closePair(ctx, q, pair, "pair_disconnected"); err != nil {
					return err
				}
			}
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: kind, Scope: project})
	})
}
