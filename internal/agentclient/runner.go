//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"agent-messenger/internal/clientapi"
)

// RunnerItem fetches at most one item authorized for automation. No generic
// history or inbox read can stand in for the server's running-room check.
func (s *Session) RunnerItem(ctx context.Context, req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
	var zero clientapi.RunnerItem
	if !req.Valid() {
		return zero, errInput
	}
	key, err := s.authorize(ctx, "read")
	if err != nil {
		return zero, err
	}
	// An explicit null or empty deadline must not be mistaken for omission.
	var page struct {
		Items []struct {
			ThreadID string         `json:"threadId"`
			ID       string         `json:"id"`
			Body     string         `json:"body"`
			Deadline jsontext.Value `json:"deadline"`
		} `json:"items"`
	}
	if err := s.client.post(ctx, "runner-item", key, req, &page); err != nil {
		return zero, err
	}
	if page.Items != nil && len(page.Items) == 0 && req.ID == "" && req.Mode == "draft" {
		return zero, nil
	}
	if len(page.Items) != 1 {
		return zero, errUnavailable
	}
	m := page.Items[0]
	if m.ThreadID != req.ThreadID || !clientapi.ValidID(m.ID) || m.ID == req.After || (req.ID != "" && req.ID != m.ID) || !clientapi.ValidText(m.Body) {
		return zero, errUnavailable
	}
	item := clientapi.RunnerItem{ThreadID: m.ThreadID, ID: m.ID, Body: m.Body}
	if req.Mode == "task" {
		if json.Unmarshal(m.Deadline, &item.Deadline) != nil || !validTaskDeadline(item.Deadline) {
			return zero, errUnavailable
		}
	} else if m.Deadline != nil {
		return zero, errUnavailable
	}
	return item, nil
}

// CheckSend verifies the extra grant before a requested publication turn.
func (s *Session) CheckSend(ctx context.Context) error {
	_, err := s.authorize(ctx, "send")
	return err
}

// Complete is the only write exposed to a runner. The server rechecks the
// assignee, state, deadline, delegation and automation limits on commit.
func (s *Session) Complete(ctx context.Context, thread, task, retryKey, result string) (string, error) {
	if !validTaskUpdate(thread, task, retryKey, "complete") || !clientapi.ValidText(result) {
		return "", errInput
	}
	key, err := s.authorize(ctx, "send")
	if err != nil {
		return "", err
	}
	return s.client.taskReceipt(ctx, "task-update", key, map[string]string{"threadId": thread, "taskId": task, "key": retryKey, "action": "complete", "result": result})
}
