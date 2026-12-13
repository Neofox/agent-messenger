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
	Local  string `json:"local"`
	Peer   string `json:"peer"`
	Thread Thread `json:"thread"`
}

type Message struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`
	Body    string    `json:"body"`
	ReplyTo string    `json:"replyTo"`
	At      time.Time `json:"at"`
}

func (s *Service) peer(owner string) *muse {
	if owner == "alex" {
		return s.muses["sam"]
	}
	return s.muses["alex"]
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
		muse, address := s.muses[owner], view.Peer
		if view.Local != muse.address {
			muse, address = s.peer(owner), view.Local
			if view.Peer != muse.address {
				return nil, identity.ErrDenied
			}
		}
		client, err := s.registry.ClientTarget(ctx, address)
		if err != nil {
			return nil, err
		}
		thread, err := projectThread(view.Thread, muse.id, muse.address, client.ID, client.Address)
		if err != nil {
			return nil, err
		}
		clients[i] = ClientConversation{Local: view.Local, Peer: view.Peer, Thread: thread}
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
		thread.Messages[i] = Message{ID: m.ID, From: from, Body: m.Body, ReplyTo: m.ReplyTo, At: m.At}
	}
	return thread, nil
}

func (s *Service) applyConversation(ctx context.Context, owner string, action Action, persistent bool) error {
	local, peer := s.muses[owner], s.peer(owner)
	token := s.tokens[owner]
	if action.Kind == "request" {
		if action.AgentID != local.id {
			return identity.ErrDenied
		}
		target := peer.id
		if action.Peer != "" {
			client, err := s.registry.ClientTarget(ctx, action.Peer)
			if err != nil {
				return err
			}
			target = client.ID
		}
		_, err := s.registry.RequestPair(ctx, token, local.sendKey, target, action.Key, action.Body)
		return err
	}

	// Restrict decisions to the same links displayed in this owner's snapshot.
	view, err := s.registry.Conversation(ctx, token, local.id, peer.id)
	if err != nil {
		return err
	}
	allowed := view.ID == action.ThreadID
	if !allowed && persistent {
		clients, err := s.registry.ClientConversations(ctx, token)
		if err != nil {
			return err
		}
		for _, client := range clients {
			if client.Thread.ID == action.ThreadID {
				allowed = action.Kind != "send" || client.Local == local.address
				break
			}
		}
	}
	if !allowed {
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
