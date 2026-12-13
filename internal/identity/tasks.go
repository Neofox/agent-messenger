package identity

import (
	"cmp"
	"context"
	"database/sql"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

const (
	taskAccepted  = "Task accepted."
	taskDeclined  = "Task declined."
	taskCancelled = "Task cancelled."
)

// TaskList contains only metadata from one approved private conversation.
type TaskList struct {
	Enabled bool   `json:"enabled"`
	Items   []Task `json:"items"`
}

// Task references the request and the latest agent-authored delivery.
type Task struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Deadline string `json:"deadline"`
	State    string `json:"state"`
	Latest   string `json:"latest"`
	Approval string `json:"approval,omitempty"`
}

// SetDelegation changes the owner's permission for both directions of a link.
func (r *Registry) SetDelegation(ctx context.Context, ownerToken, threadID string, enabled bool) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		contact, err := q.TaskContactByID(ctx, threadID)
		if err != nil {
			return requiredRow(err)
		}
		if contact.OwnerID != owner.ID || (contact.Enabled != 0) == enabled {
			return ErrDenied
		}
		kind := "delegation_enabled"
		if enabled {
			if err := taskCapacity(ctx, q, threadID); err != nil {
				return err
			}
			err = q.EnableDelegation(ctx, threadID)
		} else {
			kind = "delegation_disabled"
			err = stopDelegation(ctx, q, threadID)
		}
		if err != nil {
			return err
		}
		return r.appendEvent(ctx, q, owner.ID, Event{
			Kind: kind, AgentID: contact.InitiatorID, Name: contact.Initiator, Scope: contact.Recipient,
		})
	})
}

func stopDelegation(ctx context.Context, q *dbgen.Queries, threadID string) error {
	if err := q.DisableDelegation(ctx, threadID); err != nil {
		return err
	}
	return stopTasks(ctx, q, dbgen.StopTasksParams{ThreadID: threadID})
}

func stopTasks(ctx context.Context, q *dbgen.Queries, params dbgen.StopTasksParams) error {
	rows, err := q.StopTasks(ctx, params)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := bindClosedAction(ctx, q, row.ID, row.Decision); err != nil {
			return err
		}
	}
	return nil
}

// ClientTasks leaves the inbox unchanged, even for tasks that have ended.
func (r *Registry) ClientTasks(ctx context.Context, readKey, threadID string) (TaskList, error) {
	var list TaskList
	err := r.write(ctx, func(q *dbgen.Queries) error {
		_, contact, err := taskClient(ctx, q, readKey, "read", threadID)
		if err != nil {
			return err
		}
		list, err = taskList(ctx, q, contact, true)
		return err
	})
	if err != nil {
		return TaskList{}, err
	}
	return list, nil
}

func taskClient(ctx context.Context, q *dbgen.Queries, token, scope, threadID string) (dbgen.ActiveAgentRow, dbgen.TaskContact, error) {
	agent, err := activeClientRow(ctx, q, token, scope)
	if err != nil {
		return agent, dbgen.TaskContact{}, err
	}
	contact, err := q.TaskContactByID(ctx, threadID)
	if err != nil {
		return agent, contact, requiredRow(err)
	}
	if agent.ID != contact.InitiatorID && agent.ID != contact.RecipientID {
		return agent, contact, ErrDenied
	}
	return agent, contact, nil
}

func taskList(ctx context.Context, q *dbgen.Queries, contact dbgen.TaskContact, agentView bool) (TaskList, error) {
	rows, err := q.TaskList(ctx, contact.ID)
	if err != nil {
		return TaskList{}, err
	}
	list := TaskList{Enabled: contact.Enabled != 0, Items: make([]Task, len(rows))}
	for i, row := range rows {
		list.Items[i] = Task{
			ID: row.ID, From: address(row.Handle, row.Name), State: row.State, Latest: row.Latest,
			Deadline: time.Unix(0, row.DeadlineNs).UTC().Format(time.RFC3339),
		}
		if agentView {
			list.Items[i].Approval = row.Approval
		}
	}
	return list, nil
}

// RequestTask delivers the original text. Its message ID identifies the task.
func (r *Registry) RequestTask(ctx context.Context, sendKey, threadID, key, deadline, body string) (string, error) {
	due, err := time.Parse(time.RFC3339, deadline)
	if err != nil || due.UTC().Format(time.RFC3339) != deadline {
		return "", ErrDenied
	}
	return r.postTask(ctx, sendKey, threadID, key, taskPost{state: "requested", deadline: due, body: body})
}

// UpdateTask delivers a linked decision or result and returns that reply's ID.
func (r *Registry) UpdateTask(ctx context.Context, sendKey, threadID, taskID, key, action, result string) (string, error) {
	if taskID == "" || (action != "complete" && action != "fail" && result != "") {
		return "", ErrDenied
	}
	post := taskPost{taskID: taskID}
	switch action {
	case "accept":
		post.state, post.body = "accepted", taskAccepted
	case "decline":
		post.state, post.body = "declined", taskDeclined
	case "cancel":
		post.state, post.body = "cancelled", taskCancelled
	case "complete":
		post.state, post.body = "completed", result
	case "fail":
		post.state, post.body = "failed", result
	default:
		return "", ErrDenied
	}
	return r.postTask(ctx, sendKey, threadID, key, post)
}

type taskPost struct {
	taskID, state, body string
	proposal            string // Canonical request required by approval-request and approval-execute only.
	deadline            time.Time
}

// Recheck the exact contact and grant even for an identical retry. A task
// action shares one commit with its inbox delivery and content-free audit.
func (r *Registry) postTask(ctx context.Context, sendKey, threadID, key string, post taskPost) (string, error) {
	if !clientapi.ValidMessage(key, post.body) {
		return "", ErrDenied
	}
	var id string
	err := r.write(ctx, func(q *dbgen.Queries) error {
		agent, contact, err := taskClient(ctx, q, sendKey, "send", threadID)
		if err != nil {
			return err
		}
		if contact.Enabled == 0 || (post.proposal != "" && contact.BothSend == 0) {
			return ErrDenied
		}
		id, err = senderRetry(ctx, q, agent.ID, key, "task")
		if err != nil {
			return err
		}
		now := r.retentionTime(ctx)
		var task dbgen.ThreadTaskRow
		if post.taskID == "" && id == "" {
			if err := post.checkRequest(ctx, q, threadID, agent.ID, now); err != nil {
				return err
			}
		} else {
			task, err = q.ThreadTask(ctx, dbgen.ThreadTaskParams{ThreadID: threadID, ID: cmp.Or(post.taskID, id)})
			if err != nil {
				return requiredRow(err)
			}
			if now.UnixNano() >= task.DeadlineNs || task.State == "stopped" || task.State == "expired" {
				return ErrDenied
			}
			if err := post.checkApproval(ctx, q, contact, task, now); err != nil {
				return err
			}
			if id != "" {
				return post.retry(ctx, q, threadID, id, task)
			}
			if !post.allowed(task.State, agent.ID == task.SenderID) {
				return ErrDenied
			}
		}
		id = newID()
		execution := post.proposal != "" && post.state == "completed"
		if err := createDirect(ctx, q, dbgen.CreateDirectMessageParams{
			ID: id, ThreadID: threadID, SenderID: agent.ID, RequestKey: key,
			Body: post.body, ReplyTo: post.taskID, AtNs: now.UnixNano(),
		}, execution); err != nil {
			return err
		}
		if post.taskID == "" {
			create := dbgen.CreateTaskParams{ID: id, DeadlineNs: post.deadline.UnixNano()}
			if post.proposal != "" {
				create.Decision = "undecided"
			}
			err = q.CreateTask(ctx, create)
		} else {
			change := dbgen.UpdateTaskParams{ID: task.ID, State: post.state, AcceptedID: task.AcceptedID}
			if post.state == "accepted" {
				change.AcceptedID = sql.NullString{String: id, Valid: true}
			} else {
				change.FinalID = sql.NullString{String: id, Valid: true}
			}
			err = q.UpdateTask(ctx, change)
		}
		if err != nil {
			return err
		}
		if post.proposal != "" || task.Decision != "" {
			if err := bindAction(ctx, q, cmp.Or(post.taskID, id)); err != nil {
				return err
			}
		}
		kind := "message_sent"
		if execution {
			kind = "simulation_executed"
		}
		return r.appendEvent(ctx, q, agent.OwnerID, Event{Kind: kind, AgentID: agent.ID, Name: agent.Name})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (p taskPost) checkRequest(ctx context.Context, q *dbgen.Queries, threadID, sender string, now time.Time) error {
	if !p.deadline.After(now) || p.deadline.After(now.Add(7*24*time.Hour)) {
		return ErrDenied
	}
	blocked, err := q.HasIncomingTask(ctx, sender)
	if err != nil {
		return err
	}
	if blocked != 0 {
		return ErrDenied
	}
	return taskCapacity(ctx, q, threadID)
}

// Leave room for the request, acceptance and final response.
func taskCapacity(ctx context.Context, q *dbgen.Queries, threadID string) error {
	capacity, err := q.ThreadCapacity(ctx, dbgen.ThreadCapacityParams{ThreadID: threadID})
	if err != nil {
		return err
	}
	if capacity.Posts+capacity.Reserved+3 > 50 {
		return ErrDenied
	}
	return nil
}

func (p taskPost) allowed(current string, requester bool) bool {
	switch p.state {
	case "cancelled":
		return requester && (current == "requested" || current == "accepted")
	case "accepted", "declined":
		return !requester && current == "requested"
	case "completed", "failed":
		return !requester && current == "accepted"
	}
	return false
}

// Apply the same operation and target checks to new posts and retries.
// Only acceptance, decline and cancellation are shared with ordinary tasks.
func (p taskPost) checkApproval(ctx context.Context, q *dbgen.Queries, contact dbgen.TaskContact, task dbgen.ThreadTaskRow, now time.Time) error {
	if task.Decision == "" {
		if p.proposal != "" {
			return ErrDenied
		}
		return nil
	}
	row, err := liveApproval(ctx, q, contact, task.ID)
	if err != nil {
		return err
	}
	switch p.state {
	case "requested":
		if p.proposal != row.Body {
			return ErrDenied
		}
	case "accepted":
		// A new review must not age out before the proposal. Exact retries
		// keep the timestamp of the original acceptance.
		if !row.AcceptedID.Valid && now.UnixNano() < row.AtNs {
			return ErrDenied
		}
	case "completed":
		if p.proposal != row.Body || row.Decision != "approved" {
			return ErrDenied
		}
	case "failed":
		return ErrDenied
	}
	return nil
}

func (p taskPost) retry(ctx context.Context, q *dbgen.Queries, threadID, id string, task dbgen.ThreadTaskRow) error {
	previous, err := q.DirectByID(ctx, id)
	if err != nil {
		return requiredRow(err)
	}
	if previous.ThreadID != threadID || previous.Body != p.body || previous.ReplyTo != p.taskID {
		return ErrDenied
	}
	if p.state == "requested" && id == task.ID && p.deadline.Equal(time.Unix(0, task.DeadlineNs)) ||
		p.state == "accepted" && id == task.AcceptedID.String ||
		p.state == task.State && id == task.FinalID.String {
		return nil
	}
	return ErrDenied
}
