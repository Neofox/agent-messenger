// Package dashboard runs local synthetic owner management.
package dashboard

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/clientid"
	"agent-messenger/internal/identity"
)

var (
	ErrOwners        = errors.New("use -owners with 1–32 unique handles for a new profile, or omit it to reopen an existing profile")
	ErrUnknownOwner  = errors.New("unknown owner")
	ErrInvalidAction = errors.New("invalid dashboard action")
	ErrStale         = errors.New("stale dashboard version")
)

type Snapshot struct {
	GuestOrigin string               `json:"guestOrigin,omitempty"`
	Guests      []identity.GuestPass `json:"guests,omitzero"`
	Automation  *identity.Automation `json:"automation,omitempty"`
	Retention   *identity.Retention  `json:"retention,omitempty"`
	Owner       string               `json:"owner"`
	Version     int64                `json:"version"`
	Agents      []Agent              `json:"agents"`
	Events      []Event              `json:"events"`
	Thread      Thread               `json:"thread,omitzero"`
	Clients     []ClientConversation `json:"clients,omitzero"`
	Groups      []ownerGroup         `json:"groups,omitzero"`
	Handoff     *Handoff             `json:"handoff,omitempty"`
}

type Handoff struct {
	PassID  string `json:"passId,omitempty"`
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Scope   string `json:"scope"`
	Secret  string `json:"secret"`
}

type Agent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	Status    string `json:"status"`
	Read      bool   `json:"read"`
	Send      bool   `json:"send"`
	Listen    bool   `json:"listen"`
	Remote    bool   `json:"remote,omitzero"`
	AutoReply bool   `json:"autoReply,omitzero"`
	*ProjectState
}

// ProjectState is included only in persistent owner snapshots.
type ProjectState struct {
	Project       string `json:"project"`
	ProjectPaused bool   `json:"projectPaused"`
}

type Event struct {
	Sequence int64     `json:"sequence"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	AgentID  string    `json:"agentId"`
	Name     string    `json:"name"`
	Scope    string    `json:"scope"`
}

type Action struct {
	Type      string                    `json:"type,omitempty"`
	PassID    string                    `json:"passId,omitempty"`
	Limits    identity.AutomationLimits `json:"limits,omitzero"`
	Target    string                    `json:"target,omitempty"`
	Retention identity.Retention        `json:"retention,omitzero"`
	Version   int64                     `json:"version"`
	Kind      string                    `json:"kind"`
	Name      string                    `json:"name,omitempty"`
	Project   string                    `json:"project,omitempty"`
	AgentID   string                    `json:"agentId,omitempty"`
	Scope     string                    `json:"scope,omitempty"`
	GroupID   string                    `json:"groupId,omitempty"`
	Member    string                    `json:"member,omitempty"`
	ThreadID  string                    `json:"threadId,omitempty"`
	MessageID string                    `json:"messageId,omitempty"`
	Key       string                    `json:"key,omitempty"`
	Body      string                    `json:"body,omitempty"`
	ReplyTo   string                    `json:"replyTo,omitempty"`
}

var uuidKey = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Each action accepts only its own fields. Comparing the entire value also
// rejects fields added for other actions in the future.
func (a Action) valid(persistent bool) bool {
	if a.Version <= 0 {
		return false
	}
	want := Action{Kind: a.Kind, Version: a.Version}
	var valid bool
	switch a.Kind {
	case "createRemote":
		want.Name = a.Name
		valid = persistent && clientapi.ValidName(a.Name)
	case "rotateRemote", "enableRemoteReplies", "disableRemoteReplies":
		want.AgentID = a.AgentID
		valid = persistent && clientid.Valid(a.AgentID)
	case "guestPass":
		want.AgentID = a.AgentID
		valid = persistent && a.AgentID != ""
	case "approveGuest", "revokeGuest":
		want.PassID = a.PassID
		valid = persistent && clientapi.ValidID(a.PassID)
	case "invite":
		want.Name = a.Name
		valid = a.Name != ""
	case "approve":
		want.AgentID, want.Project = a.AgentID, a.Project
		valid = a.AgentID != "" && (a.Project != "") == persistent
	case "disable":
		want.AgentID = a.AgentID
		valid = a.AgentID != ""
	case "rotate", "revoke":
		want.AgentID, want.Scope = a.AgentID, a.Scope
		valid = a.AgentID != "" && (a.Scope == "read" || a.Scope == "send" || a.Scope == "listen")
	case "setAutomationLimits":
		want.Limits = a.Limits
		valid = persistent && a.Limits.Valid()
	case "stopAutomation", "resumeAutomation":
		want.Scope, want.Target = a.Scope, a.Target
		valid = persistent && ((a.Scope == "agent" && clientid.Valid(a.Target)) ||
			(a.Scope == "project" && clientapi.ValidName(a.Target)) ||
			((a.Scope == "thread" || a.Scope == "group") && clientapi.ValidID(a.Target)))
	case "setRetention":
		want.Retention = a.Retention
		valid = persistent && a.Retention.Valid()
	case "pauseProject", "resumeProject":
		want.Project = a.Project
		valid = persistent && a.Project != ""
	case "allowMessageType", "blockMessageType":
		want.ThreadID, want.Type = a.ThreadID, a.Type
		valid = persistent && clientapi.ValidID(a.ThreadID) && clientapi.ValidMessageType(a.Type)
	case "enableDelegation", "disableDelegation":
		want.ThreadID = a.ThreadID
		valid = persistent && clientapi.ValidID(a.ThreadID)
	case "allow", "accept", "decline", "withdraw", "disconnect":
		want.ThreadID = a.ThreadID
		valid = a.ThreadID != "" && (persistent || a.Kind != "allow")
	case "markRead", "unshare":
		want.ThreadID, want.MessageID = a.ThreadID, a.MessageID
		valid = a.ThreadID != "" && a.MessageID != "" && (persistent || a.Kind != "unshare")
	case "approveGroup", "declineGroup", "closeGroup":
		want.GroupID = a.GroupID
		valid = persistent && clientapi.ValidID(a.GroupID)
	case "addMember", "removeMember":
		want.GroupID, want.Member = a.GroupID, a.Member
		valid = persistent && clientapi.ValidID(a.GroupID) && clientapi.ValidAddress(a.Member)
	case "markGroupRead", "unshareGroup":
		want.GroupID, want.MessageID = a.GroupID, a.MessageID
		valid = persistent && clientapi.ValidID(a.GroupID) && clientapi.ValidID(a.MessageID)
	case "request":
		want.AgentID, want.Key, want.Body = a.AgentID, a.Key, a.Body
		valid = !persistent && a.AgentID != "" && uuidKey.MatchString(a.Key) && a.Body != ""
	case "send":
		want.ThreadID, want.Key, want.Body, want.ReplyTo = a.ThreadID, a.Key, a.Body, a.ReplyTo
		valid = !persistent && a.ThreadID != "" && uuidKey.MatchString(a.Key) && a.Body != ""
	}
	return valid && a == want
}

// Service serializes all registry access for the configured owners.
type Service struct {
	guestOrigin  string
	wake         guestWake
	persistent   bool
	mu           sync.Mutex
	inboxChanged chan struct{}
	registry     *identity.Registry
	tokens       map[string]string
	muses        map[string]*muse
}

func bootstrapService(ctx context.Context, registry *identity.Registry, handles ...string) (*Service, error) {
	owners, err := registry.Bootstrap(ctx, handles...)
	if err != nil {
		return nil, err
	}
	s := &Service{registry: registry, tokens: make(map[string]string)}
	for _, owner := range owners {
		s.tokens[owner.Handle] = owner.Token
	}
	return s, nil
}

func newDemoService(ctx context.Context, registry *identity.Registry) (*Service, error) {
	s, err := bootstrapService(ctx, registry, "alex", "sam")
	if err != nil {
		return nil, err
	}
	s.muses = make(map[string]*muse)
	for _, seed := range []struct{ owner, name, status string }{
		{"alex", "muse", "active"},
		{"alex", "codex", "active"},
		{"alex", "gemini", "active"},
		{"alex", "deepseek", "pending"},
		{"alex", "scout", "disabled"},
		{"sam", "muse", "active"},
	} {
		token := s.tokens[seed.owner]
		agent, sendKey, err := s.invite(ctx, token, seed.name)
		if err != nil {
			return nil, err
		}
		id := agent.ID
		if seed.name == "muse" {
			s.muses[seed.owner] = &muse{id: id, address: agent.Address, sendKey: sendKey}
		}
		if seed.status == "pending" {
			continue
		}
		if err := registry.Approve(ctx, token, id); err != nil {
			return nil, err
		}
		if seed.status == "disabled" {
			if err := registry.Disable(ctx, token, id); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

// Persistent profiles begin with the configured owners and no agent credentials.
func newProfileService(ctx context.Context, registry *identity.Registry, handles ...string) (*Service, error) {
	s, err := bootstrapService(ctx, registry, handles...)
	if err != nil {
		return nil, err
	}
	if err := registry.InitializeProfile(ctx); err != nil {
		return nil, err
	}
	s.persistent = true
	return s, nil
}

func resumeService(ctx context.Context, registry *identity.Registry) (*Service, error) {
	owners, err := registry.ResumeProfile(ctx)
	if err != nil {
		return nil, err
	}
	s := &Service{persistent: true, registry: registry, tokens: make(map[string]string)}
	for _, o := range owners {
		s.tokens[o.Handle] = o.Token
	}
	return s, nil
}

// invite simulates only the claim. Only seeded Muses keep their send keys.
func (s *Service) invite(ctx context.Context, token, name string) (identity.Agent, string, error) {
	invitation, err := s.registry.Invite(ctx, token, name)
	if err != nil {
		return identity.Agent{}, "", err
	}
	agent, keys, err := s.registry.Claim(ctx, invitation)
	return agent, keys.Send, err
}

// snapshotLocked returns a consistent, credential-free view of one owner's registry.
func (s *Service) snapshotLocked(ctx context.Context, owner string) (Snapshot, error) {
	token, ok := s.tokens[owner]
	if !ok {
		return Snapshot{}, ErrUnknownOwner
	}
	var retention *identity.Retention
	if s.persistent {
		// One cutoff for the policy, audit version and all owner projections.
		ctx = s.registry.WithRetentionTime(ctx)
		policy, err := s.registry.Retention(ctx, token)
		if err != nil {
			return Snapshot{}, err
		}
		retention = &policy
	}
	agents, err := s.registry.Agents(ctx, token)
	if err != nil {
		return Snapshot{}, err
	}
	events, err := s.registry.Audit(ctx, token)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{
		GuestOrigin: s.guestOrigin,
		Owner:       owner, Version: int64(len(events)), Retention: retention,
		Agents: make([]Agent, len(agents)), Events: make([]Event, 0, len(events)),
	}
	for i, agent := range agents {
		snap.Agents[i] = Agent{
			ID: agent.ID, Name: agent.Name, Address: agent.Address, Status: agent.Status,
			Read: agent.Read, Send: agent.Send, Listen: agent.Listen,
			Remote: agent.Remote, AutoReply: agent.AutoReply,
		}
		if s.persistent {
			snap.Agents[i].ProjectState = &ProjectState{Project: agent.Project, ProjectPaused: agent.ProjectPaused}
		}
	}
	for _, event := range events {
		// The Activity view doesn't know approval decisions. They still
		// advance Version so other tabs must refresh before writing.
		switch event.Kind {
		case "action_approved", "action_refused", "action_withdrawn":
			continue
		}
		snap.Events = append(snap.Events, Event(event))
	}
	if s.persistent {
		snap.Guests, err = s.registry.Guests(ctx, token)
		if err != nil {
			return Snapshot{}, err
		}
		var automation identity.Automation
		automation, err = s.registry.Automation(ctx, token)
		if err != nil {
			return Snapshot{}, err
		}
		snap.Automation = &automation
		snap.Clients, err = s.clientConversations(ctx, owner)
		if err == nil {
			snap.Groups, err = s.ownerGroups(ctx, token)
		}
	} else {
		snap.Thread, err = s.conversation(ctx, owner)
	}
	if err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// The caller holds the lock across the version check, all registry operations and
// readback. A failed claim can leave an invitation event, so callers must
// refresh after an uncertain failure before making another decision.
func (s *Service) applyLocked(ctx context.Context, owner string, action Action) (Snapshot, error) {
	token, ok := s.tokens[owner]
	if !ok {
		return Snapshot{}, ErrUnknownOwner
	}
	if !action.valid(s.persistent) {
		return Snapshot{}, ErrInvalidAction
	}
	if s.persistent {
		// Use the same expiration cutoff for the version check and action.
		ctx = s.registry.WithRetentionTime(ctx)
	}
	version, err := s.registry.AuditVersion(ctx, token)
	if err != nil {
		return Snapshot{}, err
	}
	if action.Version != version {
		return Snapshot{}, ErrStale
	}
	var replacement string
	var handoff *Handoff
	switch action.Kind {
	case "createRemote", "rotateRemote", "enableRemoteReplies", "disableRemoteReplies":
		if s.guestOrigin == "" {
			return Snapshot{}, ErrInvalidAction
		}
		switch action.Kind {
		case "createRemote":
			handoff = &Handoff{Kind: action.Kind, Address: "@" + owner + "/" + action.Name}
			_, handoff.Secret, err = s.registry.CreateRemote(ctx, token, action.Name)
		case "rotateRemote":
			replacement, err = s.registry.RotateRemote(ctx, token, action.AgentID)
		default:
			err = s.registry.SetRemoteReplies(ctx, token, action.AgentID, action.Kind == "enableRemoteReplies")
		}
	case "guestPass":
		var g identity.GuestPass
		g, err = s.registry.IssueGuest(ctx, token, action.AgentID)
		handoff = &Handoff{Kind: action.Kind, Address: g.Host, PassID: g.ID, Secret: g.Secret}
	case "approveGuest", "revokeGuest":
		err = s.registry.ReviewGuest(ctx, token, action.PassID, action.Kind == "approveGuest")
	case "allowMessageType", "blockMessageType":
		err = s.registry.SetMessageType(ctx, token, action.ThreadID, action.Type, action.Kind == "allowMessageType")
	case "enableDelegation", "disableDelegation":
		err = s.registry.SetDelegation(ctx, token, action.ThreadID, action.Kind == "enableDelegation")
	case "setAutomationLimits":
		err = s.registry.SetAutomationLimits(ctx, token, action.Limits)
	case "stopAutomation", "resumeAutomation":
		err = s.registry.SetAutomationStop(ctx, token, action.Scope, action.Target, action.Kind == "stopAutomation")
	case "setRetention":
		err = s.registry.SetRetention(ctx, token, action.Retention)
	case "invite":
		if s.persistent {
			handoff = &Handoff{Kind: "invite", Address: "@" + owner + "/" + action.Name}
			handoff.Secret, err = s.registry.Invite(ctx, token, action.Name)
		} else {
			_, _, err = s.invite(ctx, token, action.Name)
		}
	case "approve":
		if s.persistent {
			err = s.registry.ApproveClient(ctx, token, action.AgentID, action.Project)
		} else {
			err = s.registry.Approve(ctx, token, action.AgentID)
		}
	case "approveGroup", "declineGroup", "closeGroup", "addMember", "removeMember", "markGroupRead", "unshareGroup":
		target := action.Member
		if action.Kind == "markGroupRead" || action.Kind == "unshareGroup" {
			target = action.MessageID
		}
		err = s.registry.ManageGroup(ctx, token, action.Kind, action.GroupID, target)
	case "pauseProject", "resumeProject":
		err = s.registry.SetProjectPaused(ctx, token, action.Project, action.Kind == "pauseProject")
	case "disable":
		err = s.registry.Disable(ctx, token, action.AgentID)
	case "rotate":
		replacement, err = s.registry.Rotate(ctx, token, action.AgentID, action.Scope)
	case "revoke":
		err = s.registry.Revoke(ctx, token, action.AgentID, action.Scope)
	default:
		err = s.applyConversation(ctx, owner, action)
	}
	if err != nil {
		return Snapshot{}, err
	}
	// Owner decisions can release held notes, hide queues or revoke a key.
	s.notifyInboxLocked()
	local := s.muses[owner]
	if local != nil && action.AgentID == local.id && (action.Kind == "disable" || action.Scope == "send") {
		// Only a successful rotation supplies a replacement. Revoke and disable clear it.
		local.sendKey = replacement
	}
	snap, err := s.snapshotLocked(ctx, owner)
	if err != nil {
		return Snapshot{}, err
	}
	if s.persistent && (action.Kind == "rotate" || action.Kind == "rotateRemote") {
		for _, agent := range snap.Agents {
			if agent.ID == action.AgentID {
				handoff = &Handoff{Kind: action.Kind, Address: agent.Address, Scope: action.Scope, Secret: replacement}
				break
			}
		}
	}
	snap.Handoff = handoff
	return snap, nil
}
