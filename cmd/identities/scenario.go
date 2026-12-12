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
	alex, sam                identity.Owner
	alexMuse, samMuse, third enrollment
	newRead                  string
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
	owners, err := r.Bootstrap(ctx, "alex", "sam")
	if err != nil || owners[0].Handle != "alex" || owners[1].Handle != "sam" || owners[0].ID == owners[1].ID {
		return false
	}
	s.alex, s.sam = owners[0], owners[1]

	var ok bool
	s.alexMuse, ok = claim(ctx, r, s.alex, "muse")
	if !ok || !errors.Is(r.Approve(ctx, s.sam.Token, s.alexMuse.agent.ID), identity.ErrDenied) ||
		r.Approve(ctx, s.alex.Token, s.alexMuse.agent.ID) != nil || !s.alexMuse.hasAllScopes(ctx, r) {
		return false
	}
	s.samMuse, ok = claim(ctx, r, s.sam, "muse")
	if !ok || r.Approve(ctx, s.sam.Token, s.samMuse.agent.ID) != nil || !s.samMuse.hasAllScopes(ctx, r) {
		return false
	}
	s.third, ok = claim(ctx, r, s.alex, "third")
	if !ok || !s.third.allDenied(ctx, r) {
		return false
	}
	_, _, err = r.Claim(ctx, s.alexMuse.invitation)
	return errors.Is(err, identity.ErrDenied) && s.changeAccess(ctx, r)
}

func (s *scenario) changeAccess(ctx context.Context, r *identity.Registry) bool {
	muse := s.alexMuse
	key, err := r.Rotate(ctx, s.alex.Token, muse.agent.ID, "read")
	if err != nil || !denied(ctx, r, muse.keys.Read, "read") || !muse.can(ctx, r, key, "read") {
		return false
	}
	s.newRead = key
	if r.Revoke(ctx, s.alex.Token, muse.agent.ID, "send") != nil ||
		!denied(ctx, r, muse.keys.Send, "send") || !muse.can(ctx, r, muse.keys.Listen, "listen") {
		return false
	}
	return r.Disable(ctx, s.alex.Token, muse.agent.ID) == nil &&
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
	muse := s.alexMuse
	_, _, replayErr := r.Claim(ctx, muse.invitation)
	_, rotateErr := r.Rotate(ctx, s.alex.Token, muse.agent.ID, "read")
	if !errors.Is(replayErr, identity.ErrDenied) || !errors.Is(rotateErr, identity.ErrDenied) ||
		!errors.Is(r.Approve(ctx, s.alex.Token, muse.agent.ID), identity.ErrDenied) ||
		!muse.allDenied(ctx, r) || !denied(ctx, r, s.newRead, "read") ||
		!s.third.allDenied(ctx, r) || !s.samMuse.hasAllScopes(ctx, r) {
		return false
	}
	return auditMatches(ctx, r, s.alex.Token, []identity.Event{
		{Kind: "owner_created"},
		{Kind: "invited", Name: "muse"},
		{Kind: "claimed", Name: "muse", AgentID: muse.agent.ID},
		{Kind: "approved", Name: "muse", AgentID: muse.agent.ID},
		{Kind: "invited", Name: "third"},
		{Kind: "claimed", Name: "third", AgentID: s.third.agent.ID},
		{Kind: "rotated", Name: "muse", AgentID: muse.agent.ID, Scope: "read"},
		{Kind: "revoked", Name: "muse", AgentID: muse.agent.ID, Scope: "send"},
		{Kind: "disabled", Name: "muse", AgentID: muse.agent.ID},
	}) && auditMatches(ctx, r, s.sam.Token, []identity.Event{
		{Kind: "owner_created"},
		{Kind: "invited", Name: "muse"},
		{Kind: "claimed", Name: "muse", AgentID: s.samMuse.agent.ID},
		{Kind: "approved", Name: "muse", AgentID: s.samMuse.agent.ID},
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
