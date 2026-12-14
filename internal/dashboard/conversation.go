package dashboard

import (
	"context"
	"time"

	"agent-messenger/internal/identity"
)

type muse struct {
	id, address, sendKey string
}

type Thread struct {
	ID          string    `json:"id"`
	State       string    `json:"state"`
	Note        string    `json:"note"`
	OwnerUnread int       `json:"ownerUnread"`
	AgentUnread int       `json:"agentUnread"`
	Messages    []Message `json:"messages"`
}

type ClientConversation struct {
	TextOnly     bool               `json:"textOnly,omitzero"`
	BlockedTypes []string           `json:"blockedTypes,omitempty"`
	Delegation   *identity.TaskList `json:"delegation,omitempty"`
	Local        string             `json:"local"`
	Peer         string             `json:"peer"`
	Thread       Thread             `json:"thread"`
}

type Message struct {
	Type       string    `json:"type,omitempty"`
	Expired    bool      `json:"expired,omitzero"`
	Attachment string    `json:"attachment,omitempty"`
	ID         string    `json:"id"`
	From       string    `json:"from"`
	Body       string    `json:"body"`
	ReplyTo    string    `json:"replyTo"`
	At         time.Time `json:"at"`
}

func (s *Service) peer(owner string) *muse {
	if owner == "jerome" {
		return s.muses["sean"]
	}
	return s.muses["jerome"]
}

func (s *Service) conversation(ctx context.Context, owner string) (Thread, error) {
	local, peer := s.muses[owner], s.peer(owner)
	view, err := s.registry.Conversation(ctx, s.tokens[owner], local.id, peer.id)
	if err != nil {
		return Thread{}, err
	}
	return projectThread(view, local.id, local.address, peer.id, peer.address)
}

func (s *Service) clientConversations(ctx context.Context, owner string) ([]ClientConversation, error) {
	views, err := s.registry.ClientConversations(ctx, s.tokens[owner])
	if err != nil {
		return nil, err
	}
	clients := make([]ClientConversation, len(views))
	for i, view := range views {
		thread, err := projectThread(view.Thread, view.LocalID, view.Local, view.PeerID, view.Peer)
		if err != nil {
			return nil, err
		}
		clients[i] = ClientConversation{
			Local: view.Local, Peer: view.Peer, Thread: thread, TextOnly: view.TextOnly,
			Delegation: view.Delegation, BlockedTypes: view.BlockedTypes,
		}
	}
	return clients, nil
}

func projectThread(view identity.Thread, firstID, firstAddress, secondID, secondAddress string) (Thread, error) {
	thread := Thread{
		ID: view.ID, State: view.State, Note: view.Note, Messages: make([]Message, len(view.Messages)),
		OwnerUnread: view.OwnerUnread, AgentUnread: view.AgentUnread,
	}
	for i, m := range view.Messages {
		var from string
		switch m.SenderID {
		case firstID:
			from = firstAddress
		case secondID:
			from = secondAddress
		default:
			return Thread{}, identity.ErrDenied
		}
		thread.Messages[i] = Message{
			ID: m.ID, From: from, Body: m.Body, ReplyTo: m.ReplyTo,
			At: m.At, Attachment: m.Attachment, Expired: m.Body == "",
		}
		if m.Body != "" && m.Type != "message" {
			thread.Messages[i].Type = m.Type
		}
	}
	return thread, nil
}

func (s *Service) applyConversation(ctx context.Context, owner string, action Action) error {
	token := s.tokens[owner]
	if s.persistent {
		// Registry decisions and read markers require the authenticated
		// owner to participate in the exact, currently eligible link.
		if action.Kind == "unshare" {
			return s.registry.OwnerUnshare(ctx, token, action.ThreadID, action.MessageID)
		}
		if action.Kind == "markRead" {
			return s.registry.MarkOwnerRead(ctx, token, action.ThreadID, action.MessageID)
		}
		return s.registry.DecidePair(ctx, token, action.ThreadID, action.Kind)
	}
	local, peer := s.muses[owner], s.peer(owner)
	if action.Kind == "request" {
		if action.AgentID != local.id {
			return identity.ErrDenied
		}
		_, err := s.registry.RequestPair(ctx, token, local.sendKey, peer.id, action.Key, action.Body)
		return err
	}

	// Restrict decisions to the same links displayed in this owner's snapshot.
	view, err := s.registry.Conversation(ctx, token, local.id, peer.id)
	if err != nil {
		return err
	}
	if view.ID != action.ThreadID {
		return identity.ErrDenied
	}
	if action.Kind == "markRead" {
		return s.registry.MarkOwnerRead(ctx, token, action.ThreadID, action.MessageID)
	}
	if action.Kind == "send" {
		_, err = s.registry.SendDirect(ctx, local.sendKey, action.ThreadID, action.Key, action.Body, action.ReplyTo)
		return err
	}
	return s.registry.DecidePair(ctx, token, action.ThreadID, action.Kind)
}
