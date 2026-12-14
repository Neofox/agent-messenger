package identity

import (
	"context"
	"strings"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

// Guest and remote conversations allow ordinary messages only.
func requireLocalTerminals(ctx context.Context, q *dbgen.Queries, p participants, threadID string) error {
	if !p.terminals() {
		return ErrDenied
	}
	limited, err := q.TextOnly(ctx, threadID)
	if err != nil {
		return requiredRow(err)
	}
	if limited != 0 {
		return ErrDenied
	}
	return nil
}

// Each owner can restrict the approved contact in both directions. An
// allowance from one owner never removes the other owner's restriction.
func checkMessageType(ctx context.Context, q *dbgen.Queries, threadID, kind string) error {
	blocked, err := q.MessageTypeBlocked(ctx, dbgen.MessageTypeBlockedParams{ThreadID: threadID, Kind: kind})
	if err != nil {
		return err
	}
	if blocked != 0 {
		return ErrDenied
	}
	return nil
}

// SetMessageType only narrows existing permissions. Delegation and owner
// decisions remain separate gates, and lifting a block never resumes work.
func (r *Registry) SetMessageType(ctx context.Context, ownerToken, threadID, kind string, enabled bool) error {
	if !clientapi.ValidMessageType(kind) {
		return ErrDenied
	}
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
		if owner.ID != p.from.OwnerID || strings.HasPrefix(p.from.Name, "guest-") {
			p.from, p.to = p.to, p.from
		}
		if owner.ID != p.from.OwnerID || !p.terminals() || pair.State != "active" {
			return ErrDenied
		}
		if kind != "message" {
			if err := requireLocalTerminals(ctx, q, p, threadID); err != nil {
				return err
			}
		}
		workflow := !clientapi.ValidTextType(kind)
		if workflow {
			if _, err := q.TaskContactByID(ctx, threadID); err != nil {
				return requiredRow(err)
			}
		}
		var changed int64
		event := "message_type_blocked"
		if enabled {
			event = "message_type_allowed"
			changed, err = q.AllowMessageType(ctx, dbgen.AllowMessageTypeParams{ThreadID: threadID, OwnerID: owner.ID, Kind: kind})
		} else {
			changed, err = q.BlockMessageType(ctx, dbgen.BlockMessageTypeParams{ThreadID: threadID, OwnerID: owner.ID, Kind: kind})
		}
		if err != nil {
			return err
		}
		if changed != 1 {
			return ErrDenied
		}
		if workflow && !enabled {
			// A result is required to finish either workflow.
			stop := dbgen.StopTasksParams{ThreadID: threadID}
			switch kind {
			case "task":
				stop.OrdinaryOnly = 1
			case "approval":
				stop.ApprovalsOnly = 1
			}
			if err := stopTasks(ctx, q, stop); err != nil {
				return err
			}
		}
		peer, err := q.OwnerHandle(ctx, p.to.OwnerID)
		if err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: event, AgentID: p.from.ID, Name: p.from.Name, Scope: kind + " " + address(peer, p.to.Name)})
	})
}
