package dashboard

import (
	"time"

	"agent-messenger/internal/clientapi"
)

type taskCommand struct {
	request struct {
		ThreadID string `json:"threadId"`
		Key      string `json:"key"`
		Body     string `json:"body"`
		Deadline string `json:"deadline"`
	}
	update struct {
		ThreadID string `json:"threadId"`
		TaskID   string `json:"taskId"`
		Key      string `json:"key"`
		Action   string `json:"action"`
		Result   string `json:"result"`
	}
}

// Reject cross-operation fields and noncanonical timestamps before entering
// the registry. The transaction decides whether the deadline is still live.
func (c *taskCommand) decode(route string, decode func(any) bool) bool {
	if route == "task-request" {
		r := &c.request
		if !decode(r) || !clientapi.ValidID(r.ThreadID) || !clientapi.ValidMessage(r.Key, r.Body) {
			return false
		}
		deadline, err := time.Parse(time.RFC3339, r.Deadline)
		return err == nil && deadline.UTC().Format(time.RFC3339) == r.Deadline
	}
	u := &c.update
	if !decode(u) || !clientapi.ValidID(u.ThreadID) || !clientapi.ValidID(u.TaskID) || !clientapi.ValidRetryKey(u.Key) {
		return false
	}
	switch u.Action {
	case "accept", "decline", "cancel":
		return u.Result == ""
	case "complete", "fail":
		return clientapi.ValidText(u.Result)
	}
	return false
}
