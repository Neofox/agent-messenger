// Package dashboard runs local synthetic owner management.
package dashboard

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"time"

	"agent-messenger/internal/identity"
)

var (
	ErrUnknownOwner  = errors.New("unknown demo owner")
	ErrInvalidAction = errors.New("invalid dashboard action")
	ErrStale         = errors.New("stale dashboard version")
)

type Snapshot struct {
	Retention *identity.Retention  `json:"retention,omitempty"`
	Owner     string               `json:"owner"`
	Version   int64                `json:"version"`
	Agents    []Agent              `json:"agents"`
	Events    []Event              `json:"events"`
	Thread    Thread               `json:"thread,omitzero"`
	Clients   []ClientConversation `json:"clients,omitzero"`
	Groups    []ownerGroup         `json:"groups,omitzero"`
	Handoff   *Handoff             `json:"handoff,omitempty"`
}

type Handoff struct {
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Scope   string `json:"scope"`
	Secret  string `json:"secret"`
}

type Agent struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Status  string `json:"status"`
	Read    bool   `json:"read"`
	Send    bool   `json:"send"`
	Listen  bool   `json:"listen"`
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
	Retention identity.Retention `json:"retention,omitzero"`
	Version   int64              `json:"version"`
	Kind      string             `json:"kind"`
	Name      string             `json:"name,omitempty"`
	Project   string             `json:"project,omitempty"`
	AgentID   string             `json:"agentId,omitempty"`
	Scope     string             `json:"scope,omitempty"`
	GroupID   string             `json:"groupId,omitempty"`
	Member    string             `json:"member,omitempty"`
	ThreadID  string             `json:"threadId,omitempty"`
	MessageID string             `json:"messageId,omitempty"`
	Key       string             `json:"key,omitempty"`
	Body      string             `json:"body,omitempty"`
	ReplyTo   string             `json:"replyTo,omitempty"`
}

var uuidKey = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (a Action) valid(persistent bool) bool {
	if a.Version <= 0 || !persistent && (a.Kind == "allow" || a.Kind == "unshare") {
		return false
	}
	if a.Kind == "setRetention" || a.Retention != (identity.Retention{}) {
		return persistent && a.Kind == "setRetention" && a.Retention.Valid() &&
			a == (Action{Kind: a.Kind, Version: a.Version, Retention: a.Retention})
	}
	if a.GroupID != "" || a.Member != "" {
		return persistent && a.validGroupAction()
	}
	if (a.Kind == "markRead" || a.Kind == "unshare") != (a.MessageID != "") {
		return false
	}
	noMessage := a.ThreadID == "" && a.Key == "" && a.Body == "" && a.ReplyTo == ""
	noAgent := a.Name == "" && a.AgentID == "" && a.Scope == ""
	if a.Kind == "pauseProject" || a.Kind == "resumeProject" {
		return persistent && a.Project != "" && noMessage && noAgent
	}
	if (a.Project != "") != (persistent && a.Kind == "approve") {
		return false
	}
	switch a.Kind {
	case "enableDelegation", "disableDelegation":
		return persistent && canonicalBase64(a.ThreadID, 16) && a == (Action{Kind: a.Kind, Version: a.Version, ThreadID: a.ThreadID})
	case "invite":
		return noMessage && a.Name != "" && a.AgentID == "" && a.Scope == ""
	case "approve", "disable":
		return noMessage && a.Name == "" && a.AgentID != "" && a.Scope == ""
	case "rotate", "revoke":
		return noMessage && a.Name == "" && a.AgentID != "" && (a.Scope == "read" || a.Scope == "send" || a.Scope == "listen")
	case "request":
		return !persistent && a.AgentID != "" && a.Name == "" && a.Scope == "" && a.ThreadID == "" &&
			a.ReplyTo == "" && uuidKey.MatchString(a.Key) && a.Body != ""
	case "allow", "accept", "decline", "withdraw", "disconnect", "markRead", "unshare":
		return noAgent && a.ThreadID != "" && a.Key == "" && a.Body == "" && a.ReplyTo == ""
	case "send":
		return !persistent && noAgent && a.ThreadID != "" && uuidKey.MatchString(a.Key) && a.Body != ""
	default:
		return false
	}
}

// Service serializes all registry access for the two simulated owners.
type Service struct {
	persistent   bool
	mu           sync.Mutex
	inboxChanged chan struct{}
	registry     *identity.Registry
	tokens       map[string]string
	muses        map[string]*muse
}

func bootstrapService(ctx context.Context, registry *identity.Registry) (*Service, error) {
	owners, err := registry.Bootstrap(ctx, "alex", "sam")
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
	s, err := bootstrapService(ctx, registry)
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

// Persistent profiles begin with two owners and no agent credentials.
func newProfileService(ctx context.Context, registry *identity.Registry) (*Service, error) {
	s, err := bootstrapService(ctx, registry)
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

// Snapshot returns a consistent, credential-free view of one owner's registry.
func (s *Service) Snapshot(ctx context.Context, owner string) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(ctx, owner)
}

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
		Owner: owner, Version: int64(len(events)), Retention: retention,
		Agents: make([]Agent, len(agents)), Events: make([]Event, len(events)),
	}
	for i, agent := range agents {
		snap.Agents[i] = Agent{
			ID: agent.ID, Name: agent.Name, Address: agent.Address, Status: agent.Status,
			Read: agent.Read, Send: agent.Send, Listen: agent.Listen,
		}
		if s.persistent {
			snap.Agents[i].ProjectState = &ProjectState{Project: agent.Project, ProjectPaused: agent.ProjectPaused}
		}
	}
	for i, event := range events {
		snap.Events[i] = Event(event)
	}
	if s.persistent {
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

// Apply holds one lock across the version check, all registry operations and
// readback. A failed claim can leave an invitation event, so callers must
// refresh after an uncertain failure before making another decision.
func (s *Service) Apply(ctx context.Context, owner string, action Action) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applyLocked(ctx, owner, action)
}

func (s *Service) applyLocked(ctx context.Context, owner string, action Action) (Snapshot, error) {
	token, ok := s.tokens[owner]
	if !ok {
		return Snapshot{}, ErrUnknownOwner
	}
	if !action.valid(s.persistent) {
		return Snapshot{}, ErrInvalidAction
	}
	if s.persistent {
		// Expiration may invalidate an earlier owner decision.
		ctx = s.registry.WithRetentionTime(ctx)
		if err := s.registry.Expire(ctx); err != nil {
			return Snapshot{}, err
		}
	}
	events, err := s.registry.Audit(ctx, token)
	if err != nil {
		return Snapshot{}, err
	}
	if action.Version != int64(len(events)) {
		return Snapshot{}, ErrStale
	}
	var replacement string
	var handoff *Handoff
	switch action.Kind {
	case "enableDelegation", "disableDelegation":
		err = s.registry.SetDelegation(ctx, token, action.ThreadID, action.Kind == "enableDelegation")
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
	if s.persistent && action.Kind == "rotate" {
		for _, agent := range snap.Agents {
			if agent.ID == action.AgentID {
				handoff = &Handoff{Kind: "rotate", Address: agent.Address, Scope: action.Scope, Secret: replacement}
				break
			}
		}
	}
	snap.Handoff = handoff
	return snap, nil
}
