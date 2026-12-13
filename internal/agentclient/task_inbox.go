package agentclient

import (
	"context"
	"math"

	"agent-messenger/internal/clientapi"
)

type taskInboxItem struct {
	taskItem
	ThreadID   string `json:"threadId"`
	NextActor  string `json:"nextActor"`
	NextAction string `json:"nextAction"`
}

func (c client) taskInbox(ctx context.Context, key string, in map[string]string) (any, error) {
	var page pageResponse[taskInboxItem]
	if err := c.post(ctx, "task-inbox", key, in, &page); err != nil {
		return nil, err
	}
	after := in["after"]
	seen := taskMessages{after: true}
	peers, threads := map[string]string{}, map[string]string{}
	var deadline, id string
	return page.validate(after, math.MaxInt, func(t taskInboxItem) (string, bool) {
		if !clientapi.ValidID(t.ThreadID) || !seen.add(t.taskItem, true) {
			return "", false
		}
		if !(t.State == "requested" && t.NextAction == "decide" || t.State == "accepted" && t.NextAction == "report") {
			return "", false
		}
		peer := t.From
		if t.From == c.local {
			peer = t.NextActor
		} else if t.NextActor != c.local {
			return "", false
		}
		if !c.validPeer(peer) || !c.sameOwner(peer) ||
			peers[t.ThreadID] != "" && peers[t.ThreadID] != peer ||
			threads[peer] != "" && threads[peer] != t.ThreadID {
			return "", false
		}
		// Canonical whole-second UTC deadlines sort chronologically as strings.
		if t.Deadline < deadline || t.Deadline == deadline && t.ID <= id {
			return "", false
		}
		deadline, id = t.Deadline, t.ID
		peers[t.ThreadID], threads[peer] = peer, t.ThreadID
		return t.ID, true
	})
}
