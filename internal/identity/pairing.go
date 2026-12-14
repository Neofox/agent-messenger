package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"agent-messenger/internal/clientapi"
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

func (p participants) terminals() bool {
	return clientid.Valid(p.from.ID) && clientid.Valid(p.to.ID)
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
	terminal := clientid.Valid(from.ID)
	if from.ID == to.ID || terminal != clientid.Valid(to.ID) || (from.OwnerID == to.OwnerID && !terminal) {
		return participants{}, ErrDenied
	}
	return participants{from, to}, nil
}

func (r *Registry) pairEvents(ctx context.Context, q *dbgen.Queries, p participants, fromKind, toKind string) error {
	if err := r.appendEvent(ctx, q, p.from.OwnerID, Event{Kind: fromKind, AgentID: p.from.ID, Name: p.from.Name}); err != nil {
		return err
	}
	if toKind == "" || p.from.OwnerID == p.to.OwnerID {
		return nil
	}
	return r.appendEvent(ctx, q, p.to.OwnerID, Event{Kind: toKind, AgentID: p.to.ID, Name: p.to.Name})
}

// RequestPair binds a demo owner's consent and a held note to one simulated peer.
func (r *Registry) RequestPair(ctx context.Context, ownerToken, sendKey, peerID, key, body string) (string, error) {
	if !clientapi.ValidMessage(key, body) {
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
		if owner.ID != sender.OwnerID || !p.active() || p.terminals() {
			return ErrDenied
		}

		link, err := r.startPair(ctx, q, p, key, body)
		id = link.ThreadID
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// startPair serializes first-note retries and conflicting starts in either
// direction. Both entry points share the sender's message key namespace.
func (r *Registry) startPair(ctx context.Context, q *dbgen.Queries, p participants, key, body string) (ClientLink, error) {
	if _, err := q.LiveRoute(ctx, dbgen.LiveRouteParams{InitiatorID: p.from.ID, RecipientID: p.to.ID}); err != nil {
		return ClientLink{}, requiredRow(err)
	}
	open, err := q.OpenPair(ctx, dbgen.OpenPairParams{LocalID: p.from.ID, PeerID: p.to.ID})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ClientLink{}, err
	}
	previous, err := directRetry(ctx, q, p.from.ID, key)
	if err == nil {
		if !previous.FirstNote || previous.ThreadID != open.ID || previous.Body != body || open.InitiatorID != p.from.ID {
			return ClientLink{}, ErrDenied
		}
		if err := checkMessageType(ctx, q, open.ID, "message"); err != nil {
			return ClientLink{}, err
		}
		state := open.State
		if state == "proposed" {
			state = "pending"
		}
		return ClientLink{ThreadID: open.ID, State: state}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ClientLink{}, err
	}
	if open.ID != "" {
		return ClientLink{}, ErrDenied
	}

	id := newID()
	if err := q.CreatePair(ctx, dbgen.CreatePairParams{ID: id, InitiatorID: p.from.ID, RecipientID: p.to.ID}); err != nil {
		return ClientLink{}, err
	}
	if err := createDirect(ctx, q, dbgen.CreateDirectMessageParams{
		ID: newID(), ThreadID: id, SenderID: p.from.ID, RequestKey: key, FirstNote: true, Body: body, AtNs: r.now().UnixNano(),
	}, false); err != nil {
		return ClientLink{}, err
	}
	fromKind, toKind := "pair_requested", "pair_received"
	if p.terminals() {
		if err := q.CreateClientLink(ctx, dbgen.CreateClientLinkParams{
			ThreadID: id, InitiatorID: p.from.ID, RecipientID: p.to.ID, SenderOwner: p.from.OwnerID, ReceiverOwner: p.to.OwnerID,
		}); err != nil {
			return ClientLink{}, err
		}
		// A guest invitation already authorized this pair. The join is its
		// only audit event, and the introduction still uses the normal limits.
		if strings.HasPrefix(p.from.Name, "guest-") {
			return ClientLink{ThreadID: id, State: "pending"}, nil
		}
		fromKind, toKind = "pair_proposed", ""
	}
	return ClientLink{ThreadID: id, State: "pending"}, r.pairEvents(ctx, q, p, fromKind, toKind)
}

func (r *Registry) transition(ctx context.Context, q *dbgen.Queries, p participants, pair dbgen.VerifiedPair, state, kind string) error {
	if state == "closed" && pair.State == "active" && p.terminals() {
		if err := stopDelegation(ctx, q, pair.ID); err != nil {
			return err
		}
		// Each removal belongs to its sender even when one owner controls both terminals.
		for _, direction := range []participants{p, {from: p.to, to: p.from}} {
			if err := r.removeShares(ctx, q, direction, pair.ID, ""); err != nil {
				return err
			}
		}
	}
	if state == "closed" && strings.HasPrefix(p.from.Name, "guest-") {
		if err := q.EndGuest(ctx, p.from.ID); err != nil {
			return err
		}
		if p.from.Status == "active" {
			if _, err := q.DisableAgent(ctx, dbgen.DisableAgentParams{OwnerID: p.from.OwnerID, ID: p.from.ID}); err != nil {
				return err
			}
		}
	}
	if err := q.SetPairState(ctx, dbgen.SetPairStateParams{ID: pair.ID, State: state}); err != nil {
		return err
	}
	if pair.State == "proposed" {
		return r.pairEvents(ctx, q, p, kind, "")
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
		live, err := q.OpenPairByID(ctx, threadID)
		if err != nil {
			return requiredRow(err)
		}
		pair := dbgen.VerifiedPair(live)
		p, err := lookupParticipants(ctx, q, pair.InitiatorID, pair.RecipientID)
		if err != nil {
			return err
		}
		if !p.active() {
			return ErrDenied
		}

		if decision == "allow" || decision == "accept" {
			if _, err := runningRoom(ctx, q, "thread", threadID); err != nil {
				return err
			}
		}
		from, to := owner.ID == p.from.OwnerID, owner.ID == p.to.OwnerID
		switch {
		case pair.State == "proposed" && from && decision == "allow":
			if to {
				if err := advanceConsent(ctx, q, threadID, "proposed", "approved"); err != nil {
					return err
				}
				return r.transition(ctx, q, p, pair, "active", "pair_allowed")
			}
			if err := advanceConsent(ctx, q, threadID, "proposed", "released"); err != nil {
				return err
			}
			return r.pairEvents(ctx, q, p, "pair_allowed", "pair_received")
		case pair.State == "pending" && to && decision == "accept":
			if p.terminals() {
				if err := advanceConsent(ctx, q, threadID, "released", "approved"); err != nil {
					return err
				}
			}
			return r.transition(ctx, q, p, pair, "active", "pair_accepted")
		case pair.State == "pending" && to && decision == "decline":
			return r.transition(ctx, q, p, pair, "closed", "pair_declined")
		case (pair.State == "pending" || pair.State == "proposed") && from && decision == "withdraw":
			return r.transition(ctx, q, p, pair, "closed", "pair_withdrawn")
		case pair.State == "active" && (from || to) && decision == "disconnect":
			return r.transition(ctx, q, p, pair, "closed", "pair_disconnected")
		default:
			return ErrDenied
		}
	})
}

// Revoking send withdraws outgoing requests and snapshots. Disabling closes every link.
func (r *Registry) closeAgentPairs(ctx context.Context, q *dbgen.Queries, agentID string, disabled bool) error {
	pairs, err := q.AgentPairs(ctx, agentID)
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		if !disabled && pair.State == "active" {
			if !clientid.Valid(agentID) {
				continue
			}
			p, err := lookupParticipants(ctx, q, pair.InitiatorID, pair.RecipientID)
			if err != nil {
				return err
			}
			if p.to.ID == agentID {
				p.from, p.to = p.to, p.from
			}
			if err := stopTasks(ctx, q, dbgen.StopTasksParams{ThreadID: pair.ID, ApprovalsOnly: 1}); err != nil {
				return err
			}
			if err := r.removeShares(ctx, q, p, pair.ID, ""); err != nil {
				return err
			}
			continue
		}
		kind := "pair_disconnected"
		if !disabled {
			if pair.InitiatorID != agentID {
				continue
			}
			kind = "pair_withdrawn"
		}
		if err := r.closePair(ctx, q, pair, kind); err != nil {
			return err
		}
	}
	return nil
}

func (r *Registry) closePair(ctx context.Context, q *dbgen.Queries, pair dbgen.VerifiedPair, kind string) error {
	p, err := lookupParticipants(ctx, q, pair.InitiatorID, pair.RecipientID)
	if err != nil {
		return err
	}
	return r.transition(ctx, q, p, pair, "closed", kind)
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
		if pair.State == "proposed" && pair.InitiatorID != localID && p.from.OwnerID != p.to.OwnerID {
			view.State = "idle"
			return nil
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
	if state == "pending" || state == "proposed" {
		if len(rows) != 1 || !rows[0].FirstNote {
			return Thread{}, errStore
		}
		view.Note = rows[0].Body
		if state == "proposed" {
			view.State = state
			return view, nil
		}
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
