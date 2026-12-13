package agentclient

import (
	"context"
	"time"

	"agent-messenger/internal/clientapi"
)

// Only the registry can judge freshness, including for an identical retry.
func validTaskDeadline(deadline string) bool {
	t, err := time.Parse(time.RFC3339, deadline)
	return err == nil && !t.IsZero() && t.UTC().Format(time.RFC3339) == deadline
}

func taskNeedsResult(action string) bool {
	return action == "complete" || action == "fail"
}

func validTaskUpdate(thread, task, key, action string) bool {
	return clientapi.ValidID(thread) && clientapi.ValidID(task) && clientapi.ValidRetryKey(key) &&
		(action == "accept" || action == "decline" || action == "cancel" || taskNeedsResult(action))
}

func (c client) taskUpdate(ctx context.Context, key string, args map[string]string) (any, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := c.post(ctx, "task-update", key, args, &out); err != nil {
		return nil, err
	}
	if !clientapi.ValidID(out.ID) || out.ID == args["taskId"] {
		return nil, errUnavailable
	}
	return out, nil
}

type taskItem struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Deadline string `json:"deadline"`
	State    string `json:"state"`
	Latest   string `json:"latest"`
}

func (t taskItem) validState(enabled bool) bool {
	switch t.State {
	case "requested":
		return enabled && t.Latest == t.ID
	case "accepted":
		return enabled && t.Latest != t.ID
	case "declined", "cancelled", "completed", "failed":
		return t.Latest != t.ID
	case "expired", "stopped":
		// Neither expiry nor a human stop generates a message.
		return true
	}
	return false
}

// Requests and their updates occupy the same message ID space.
type taskMessages map[string]bool

func (seen taskMessages) add(t taskItem, enabled bool) bool {
	if !clientapi.ValidID(t.ID) || !clientapi.ValidID(t.Latest) || seen[t.ID] || seen[t.Latest] ||
		!validTaskDeadline(t.Deadline) || !t.validState(enabled) {
		return false
	}
	seen[t.ID], seen[t.Latest] = true, true
	return true
}

func (c client) tasks(ctx context.Context, key, thread string) (any, error) {
	var out struct {
		Enabled *bool      `json:"enabled"`
		Items   []taskItem `json:"items"`
	}
	if err := c.post(ctx, "tasks", key, map[string]string{"threadId": thread}, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil || out.Items == nil || len(out.Items) > 50 {
		return nil, errUnavailable
	}
	seen := taskMessages{}
	var peer string
	for _, t := range out.Items {
		if !seen.add(t, *out.Enabled) {
			return nil, errUnavailable
		}
		if t.From != c.local {
			if !c.validPeer(t.From) || !c.sameOwner(t.From) || peer != "" && peer != t.From {
				return nil, errUnavailable
			}
			peer = t.From
		}
	}
	return out, nil
}
