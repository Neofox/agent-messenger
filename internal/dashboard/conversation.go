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
	ID       string    `json:"id"`
	State    string    `json:"state"`
	Note     string    `json:"note"`
	Messages []Message `json:"messages"`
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
	thread := Thread{ID: view.ID, State: view.State, Note: view.Note, Messages: make([]Message, len(view.Messages))}
	for i, m := range view.Messages {
		var from string
		switch m.SenderID {
		case local.id:
			from = local.address
		case peer.id:
			from = peer.address
		default:
			return Thread{}, identity.ErrDenied
		}
		thread.Messages[i] = Message{ID: m.ID, From: from, Body: m.Body, ReplyTo: m.ReplyTo, At: m.At}
	}
	return thread, nil
}

func (s *Service) applyConversation(ctx context.Context, owner string, action Action) error {
	local, peer := s.muses[owner], s.peer(owner)
	token := s.tokens[owner]
	if action.Kind == "request" {
		if action.AgentID != local.id {
			return identity.ErrDenied
		}
		_, err := s.registry.RequestPair(ctx, token, local.sendKey, peer.id, action.Key, action.Body)
		return err
	}

	// An owner may control other agents. Only the seeded pair is in scope.
	view, err := s.registry.Conversation(ctx, token, local.id, peer.id)
	if err != nil {
		return err
	}
	if view.ID != action.ThreadID {
		return identity.ErrDenied
	}
	if action.Kind == "send" {
		_, err = s.registry.SendDirect(ctx, local.sendKey, action.ThreadID, action.Key, action.Body, action.ReplyTo)
		return err
	}
	return s.registry.DecidePair(ctx, token, action.ThreadID, action.Kind)
}
