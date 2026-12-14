package main

import (
	"context"
	"errors"

	"agent-messenger/internal/identity"
)

type enrollment struct {
	agent      identity.Agent
	keys       identity.Keys
	invitation string
}

type scenario struct {
	jerome, sean                identity.Owner
	jeromeMuse, seanMuse, third enrollment
	newRead                     string
}

func claim(ctx context.Context, r *identity.Registry, owner identity.Owner, name string) (enrollment, bool) {
	invite, err := r.Invite(ctx, owner.Token, name)
	if err != nil {
		return enrollment{}, false
	}
	agent, keys, err := r.Claim(ctx, invite)
	return enrollment{agent, keys, invite}, err == nil && agent.ID != "" &&
		agent.OwnerID == owner.ID && agent.Address == "@"+owner.Handle+"/"+name
}

func (s *scenario) enroll(ctx context.Context, r *identity.Registry) bool {
	owners, err := r.Bootstrap(ctx, "jerome", "sean")
	if err != nil || owners[0].Handle != "jerome" || owners[1].Handle != "sean" || owners[0].ID == owners[1].ID {
		return false
	}
	s.jerome, s.sean = owners[0], owners[1]

	var ok bool
	s.jeromeMuse, ok = claim(ctx, r, s.jerome, "muse")
	if !ok || !errors.Is(r.Approve(ctx, s.sean.Token, s.jeromeMuse.agent.ID), identity.ErrDenied) ||
		r.Approve(ctx, s.jerome.Token, s.jeromeMuse.agent.ID) != nil || !s.jeromeMuse.hasAllScopes(ctx, r) {
		return false
	}
	s.seanMuse, ok = claim(ctx, r, s.sean, "muse")
	if !ok || r.Approve(ctx, s.sean.Token, s.seanMuse.agent.ID) != nil || !s.seanMuse.hasAllScopes(ctx, r) {
		return false
	}
	s.third, ok = claim(ctx, r, s.jerome, "third")
	if !ok || !s.third.allDenied(ctx, r) {
		return false
	}
	_, _, err = r.Claim(ctx, s.jeromeMuse.invitation)
	return errors.Is(err, identity.ErrDenied) && s.changeAccess(ctx, r)
}

func (s *scenario) changeAccess(ctx context.Context, r *identity.Registry) bool {
	muse := s.jeromeMuse
	key, err := r.Rotate(ctx, s.jerome.Token, muse.agent.ID, "read")
	if err != nil || !denied(ctx, r, muse.keys.Read, "read") || !muse.can(ctx, r, key, "read") {
		return false
	}
	s.newRead = key
	if r.Revoke(ctx, s.jerome.Token, muse.agent.ID, "send") != nil ||
		!denied(ctx, r, muse.keys.Send, "send") || !muse.can(ctx, r, muse.keys.Listen, "listen") {
		return false
	}
	return r.Disable(ctx, s.jerome.Token, muse.agent.ID) == nil &&
		denied(ctx, r, s.newRead, "read") && muse.allDenied(ctx, r)
}

func denied(ctx context.Context, r *identity.Registry, token, scope string) bool {
	_, err := r.Authenticate(ctx, token, scope)
	return errors.Is(err, identity.ErrDenied)
}

func (e enrollment) can(ctx context.Context, r *identity.Registry, key, scope string) bool {
	got, err := r.Authenticate(ctx, key, scope)
	return err == nil && got == e.agent
}

func (e enrollment) hasAllScopes(ctx context.Context, r *identity.Registry) bool {
	return e.can(ctx, r, e.keys.Read, "read") && e.can(ctx, r, e.keys.Send, "send") &&
		e.can(ctx, r, e.keys.Listen, "listen")
}

func (e enrollment) allDenied(ctx context.Context, r *identity.Registry) bool {
	return denied(ctx, r, e.keys.Read, "read") && denied(ctx, r, e.keys.Send, "send") &&
		denied(ctx, r, e.keys.Listen, "listen")
}

func (s *scenario) verifyReopen(ctx context.Context, r *identity.Registry) bool {
	muse := s.jeromeMuse
	_, _, replayErr := r.Claim(ctx, muse.invitation)
	_, rotateErr := r.Rotate(ctx, s.jerome.Token, muse.agent.ID, "read")
	if !errors.Is(replayErr, identity.ErrDenied) || !errors.Is(rotateErr, identity.ErrDenied) ||
		!errors.Is(r.Approve(ctx, s.jerome.Token, muse.agent.ID), identity.ErrDenied) ||
		!muse.allDenied(ctx, r) || !denied(ctx, r, s.newRead, "read") ||
		!s.third.allDenied(ctx, r) || !s.seanMuse.hasAllScopes(ctx, r) {
		return false
	}
	return auditMatches(ctx, r, s.jerome.Token, []identity.Event{
		{Kind: "owner_created"},
		{Kind: "invited", Name: "muse"},
		{Kind: "claimed", Name: "muse", AgentID: muse.agent.ID},
		{Kind: "approved", Name: "muse", AgentID: muse.agent.ID},
		{Kind: "invited", Name: "third"},
		{Kind: "claimed", Name: "third", AgentID: s.third.agent.ID},
		{Kind: "rotated", Name: "muse", AgentID: muse.agent.ID, Scope: "read"},
		{Kind: "revoked", Name: "muse", AgentID: muse.agent.ID, Scope: "send"},
		{Kind: "disabled", Name: "muse", AgentID: muse.agent.ID},
	}) && auditMatches(ctx, r, s.sean.Token, []identity.Event{
		{Kind: "owner_created"},
		{Kind: "invited", Name: "muse"},
		{Kind: "claimed", Name: "muse", AgentID: s.seanMuse.agent.ID},
		{Kind: "approved", Name: "muse", AgentID: s.seanMuse.agent.ID},
	})
}

func auditMatches(ctx context.Context, r *identity.Registry, token string, want []identity.Event) bool {
	got, err := r.Audit(ctx, token)
	if err != nil || len(got) != len(want) {
		return false
	}
	for i, event := range got {
		expected := want[i]
		if event.Kind != expected.Kind || event.Name != expected.Name ||
			event.AgentID != expected.AgentID || event.Scope != expected.Scope {
			return false
		}
	}
	return true
}
