package agentclient

import (
	"context"
	"encoding/json/v2"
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

func validApprovalArgs(route string, a map[string]string) bool {
	if len(a) != 5 || !clientapi.ValidID(a["threadId"]) || !clientapi.ValidRetryKey(a["key"]) {
		return false
	}
	switch route {
	case "approval-request":
		return clientapi.ValidProposal(a["venue"], a["slot"], a["deadline"])
	case "approval-execute":
		return clientapi.ValidID(a["taskId"]) && clientapi.ValidReservation(a["venue"], a["slot"])
	}
	return false
}

func (c client) taskReply(ctx context.Context, route, key string, args map[string]string) (any, error) {
	id, err := c.taskReceipt(ctx, route, key, args)
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": id}, nil
}

func (c client) taskReceipt(ctx context.Context, route, key string, args map[string]string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := c.post(ctx, route, key, args, &out); err != nil {
		return "", err
	}
	if !clientapi.ValidID(out.ID) || out.ID == args["taskId"] {
		return "", errUnavailable
	}
	return out.ID, nil
}

// Absence means an ordinary task. Explicit null and empty values are invalid.
type approvalStatus string

func (a *approvalStatus) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil || value == "" {
		return errUnavailable
	}
	*a = approvalStatus(value)
	return nil
}

type taskItem struct {
	ID       string         `json:"id"`
	From     string         `json:"from"`
	Deadline string         `json:"deadline"`
	State    string         `json:"state"`
	Latest   string         `json:"latest"`
	Approval approvalStatus `json:"approval,omitempty"`
}

func (t taskItem) validApproval() bool {
	switch t.Approval {
	case "":
		return true
	case "review":
		return t.State == "requested"
	case "pending", "approved":
		return t.State == "accepted"
	case "refused", "withdrawn":
		return t.State == "stopped" && t.Latest != t.ID
	case "used":
		return t.State == "completed"
	case "closed":
		return t.State == "declined" || t.State == "cancelled" || t.State == "expired" || t.State == "stopped"
	}
	return false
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
		!validTaskDeadline(t.Deadline) || !t.validState(enabled) || !t.validApproval() {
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
	if out.Enabled == nil || out.Items == nil {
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
