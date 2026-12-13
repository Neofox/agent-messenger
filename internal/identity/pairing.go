package identity

import (
	"context"
	"database/sql"
	"errors"

	"agent-messenger/internal/clientid"
	"agent-messenger/internal/identity/dbgen"
)

// Thread is an owner's view of one pair. Only pending requests expose Note.
type Thread struct {
	ID, State, Note          string
	OwnerUnread, AgentUnread int
	Messages                 []DirectMessage
}

type participants struct {
	from, to dbgen.Agent
}

func (p participants) active() bool {
	return p.from.Status == "active" && p.to.Status == "active"
}

func requiredRow(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrDenied
	}
	return err
}

func lookupParticipants(ctx context.Context, q *dbgen.Queries, fromID, toID string) (participants, error) {
	from, err := q.AgentByID(ctx, fromID)
	if err != nil {
		return participants{}, requiredRow(err)
	}
	to, err := q.AgentByID(ctx, toID)
	if err != nil {
		return participants{}, requiredRow(err)
	}
	if from.OwnerID == to.OwnerID {
		return participants{}, ErrDenied
	}
	return participants{from, to}, nil
}

func (r *Registry) pairEvents(ctx context.Context, q *dbgen.Queries, p participants, fromKind, toKind string) error {
	if err := r.appendEvent(ctx, q, p.from.OwnerID, Event{Kind: fromKind, AgentID: p.from.ID, Name: p.from.Name}); err != nil {
		return err
	}
	return r.appendEvent(ctx, q, p.to.OwnerID, Event{Kind: toKind, AgentID: p.to.ID, Name: p.to.Name})
}

// RequestPair binds the owner's consent and a held note to one exact peer.
func (r *Registry) RequestPair(ctx context.Context, ownerToken, sendKey, peerID, key, body string) (string, error) {
	if !validMessage(key, body) {
		return "", ErrDenied
	}
	var id string
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		sender, err := q.ActiveAgent(ctx, dbgen.ActiveAgentParams{TokenDigest: tokenDigest(sendKey), Scope: "send"})
		if err != nil {
			return requiredRow(err)
		}
		p, err := lookupParticipants(ctx, q, sender.ID, peerID)
		if err != nil {
			return err
		}
		if owner.ID != sender.OwnerID || !p.active() {
			return ErrDenied
		}

		open, err := q.OpenPair(ctx, dbgen.OpenPairParams{LocalID: sender.ID, PeerID: peerID})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		previous, err := q.DirectByKey(ctx, dbgen.DirectByKeyParams{SenderID: sender.ID, RequestKey: key})
		if err == nil {
			if !previous.FirstNote || previous.ThreadID != open.ID || previous.Body != body {
				return ErrDenied
			}
			id = open.ID
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if open.ID != "" {
			return ErrDenied
		}

		id = newID()
		if err := q.CreatePair(ctx, dbgen.CreatePairParams{ID: id, InitiatorID: sender.ID, RecipientID: peerID}); err != nil {
			return err
		}
		if err := q.CreateDirectMessage(ctx, dbgen.CreateDirectMessageParams{
			ID: newID(), ThreadID: id, SenderID: sender.ID, RequestKey: key, FirstNote: true, Body: body, AtNs: r.now().UnixNano(),
		}); err != nil {
			return err
		}
		return r.pairEvents(ctx, q, p, "pair_requested", "pair_received")
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (r *Registry) transition(ctx context.Context, q *dbgen.Queries, p participants, id, state, kind string) error {
	if err := q.SetPairState(ctx, dbgen.SetPairStateParams{ID: id, State: state}); err != nil {
		return err
	}
	return r.pairEvents(ctx, q, p, kind, kind)
}

// DecidePair applies one owner decision to a still-open thread.
func (r *Registry) DecidePair(ctx context.Context, ownerToken, threadID, decision string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		pair, err := q.OpenPairByID(ctx, threadID)
		if err != nil {
			return requiredRow(err)
		}
		p, err := lookupParticipants(ctx, q, pair.InitiatorID, pair.RecipientID)
		if err != nil {
			return err
		}
		if !p.active() {
			return ErrDenied
		}

		from, to := owner.ID == p.from.OwnerID, owner.ID == p.to.OwnerID
		switch {
		case pair.State == "pending" && to && decision == "accept":
			return r.transition(ctx, q, p, threadID, "active", "pair_accepted")
		case pair.State == "pending" && to && decision == "decline":
			return r.transition(ctx, q, p, threadID, "closed", "pair_declined")
		case pair.State == "pending" && from && decision == "withdraw":
			return r.transition(ctx, q, p, threadID, "closed", "pair_withdrawn")
		case pair.State == "active" && (from || to) && decision == "disconnect":
			return r.transition(ctx, q, p, threadID, "closed", "pair_disconnected")
		default:
			return ErrDenied
		}
	})
}

// Revocation only withdraws outgoing requests. Disabling closes every link.
func (r *Registry) closeAgentPairs(ctx context.Context, q *dbgen.Queries, agentID string, disabled bool) error {
	pairs, err := q.AgentPairs(ctx, agentID)
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		kind := "pair_disconnected"
		if !disabled {
			if pair.InitiatorID != agentID || pair.State != "pending" {
				continue
			}
			kind = "pair_withdrawn"
		}
		p, err := lookupParticipants(ctx, q, pair.InitiatorID, pair.RecipientID)
		if err != nil {
			return err
		}
		if err := r.transition(ctx, q, p, pair.ID, "closed", kind); err != nil {
			return err
		}
	}
	return nil
}

// Conversation checks the local owner and reads both identities and content
// under one lock, independently of the agents' read grants.
func (r *Registry) Conversation(ctx context.Context, ownerToken, localID, peerID string) (Thread, error) {
	var view Thread
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		p, err := lookupParticipants(ctx, q, localID, peerID)
		if err != nil {
			return err
		}
		if p.from.OwnerID != owner.ID {
			return ErrDenied
		}
		if !p.active() {
			view.State = "unavailable"
			return nil
		}
		pair, err := q.OpenPair(ctx, dbgen.OpenPairParams{LocalID: localID, PeerID: peerID})
		if errors.Is(err, sql.ErrNoRows) {
			view.State = "idle"
			return nil
		}
		if err != nil {
			return err
		}
		view, err = threadView(ctx, q, pair.ID, pair.State, pair.InitiatorID, localID, peerID)
		return err
	})
	if err != nil {
		return Thread{}, err
	}
	return view, nil
}

func threadView(ctx context.Context, q *dbgen.Queries, id, state, initiatorID, localID, peerID string) (Thread, error) {
	var view Thread
	rows, err := q.ThreadMessages(ctx, id)
	if err != nil {
		return Thread{}, err
	}
	view.ID = id
	if state == "pending" {
		if len(rows) != 1 || !rows[0].FirstNote {
			return Thread{}, errStore
		}
		view.Note = rows[0].Body
		view.State = "incoming"
		if initiatorID == localID {
			view.State = "outgoing"
		}
		return view, nil
	}
	counts, err := q.ThreadUnread(ctx, dbgen.ThreadUnreadParams{
		LocalID: localID, ThreadID: id, PeerID: peerID,
	})
	if err != nil {
		return Thread{}, err
	}
	view.State = "active"
	view.OwnerUnread = int(counts.OwnerUnread)
	if clientid.Valid(localID) {
		view.AgentUnread = int(counts.AgentUnread)
	}
	for _, row := range rows {
		view.Messages = append(view.Messages, directMessage(row))
	}
	return view, nil
}
