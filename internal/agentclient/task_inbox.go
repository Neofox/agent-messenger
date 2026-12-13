package agentclient

import (
	"context"
	"math"
	"strings"

	"agent-messenger/internal/clientapi"
)

type taskInboxItem struct {
	taskItem
	ThreadID   string `json:"threadId"`
	NextActor  string `json:"nextActor"`
	NextAction string `json:"nextAction"`
}

// State and approval have already been checked together. Closed work must
// never appear in this inbox, even if its nextAction is missing.
func (t taskInboxItem) validNextAction() bool {
	switch t.State {
	case "requested":
		return t.NextAction == "decide"
	case "accepted":
		switch t.Approval {
		case "pending":
			return t.NextAction == "approve"
		case "approved":
			return t.NextAction == "execute"
		default:
			return t.NextAction == "report"
		}
	}
	return false
}

func (c client) taskInbox(ctx context.Context, key string, in map[string]string) (any, error) {
	var page pageResponse[taskInboxItem]
	if err := c.post(ctx, "task-inbox", key, in, &page); err != nil {
		return nil, err
	}
	after := in["after"]
	seen := taskMessages{after: true}
	peers, threads := map[string]string{}, map[string]string{}
	owner, _, _ := strings.Cut(c.local, "/")
	var deadline, id string
	return page.validate(after, math.MaxInt, func(t taskInboxItem) (string, bool) {
		if !clientapi.ValidID(t.ThreadID) || !seen.add(t.taskItem, true) || !t.validNextAction() {
			return "", false
		}
		peer := t.From
		if t.Approval == "pending" {
			if t.NextActor != owner {
				return "", false
			}
		} else if t.From == c.local {
			peer = t.NextActor
		} else if t.NextActor != c.local {
			return "", false
		}
		// Only a pending outgoing row leaves the peer undisclosed.
		if t.Approval != "pending" || t.From != c.local {
			if !c.validPeer(peer) || !c.sameOwner(peer) ||
				peers[t.ThreadID] != "" && peers[t.ThreadID] != peer ||
				threads[peer] != "" && threads[peer] != t.ThreadID {
				return "", false
			}
			peers[t.ThreadID], threads[peer] = peer, t.ThreadID
		}
		// Canonical whole-second UTC deadlines sort chronologically as strings.
		if t.Deadline < deadline || t.Deadline == deadline && t.ID <= id {
			return "", false
		}
		deadline, id = t.Deadline, t.ID
		return t.ID, true
	})
}
