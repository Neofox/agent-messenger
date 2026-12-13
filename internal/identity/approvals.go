package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"strings"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity/dbgen"
)

const (
	proposalPrefix     = "Simulated reservation for two at "
	reservationReceipt = "Simulated reservation for two recorded. No real booking was made."
)

// Approval is the owner's view of a reviewed proposal. Only a retained
// request supplies the target, including for completed or stopped tasks.
type Approval struct {
	ThreadID string `json:"threadId"`
	TaskID   string `json:"taskId"`
	Project  string `json:"project"`
	From     string `json:"from"`
	Executor string `json:"executor"`
	Venue    string `json:"venue"`
	Slot     string `json:"slot"`
	Deadline string `json:"deadline"`
	Status   string `json:"status"`
}

func proposalBody(venue, slot string) string {
	return proposalPrefix + venue + " on " + slot + "."
}

// RequestApproval consumes the same capacity and sender key as a task.
func (r *Registry) RequestApproval(ctx context.Context, sendKey, threadID, key, venue, slot, deadline string) (string, error) {
	if !clientapi.ValidProposal(venue, slot, deadline) {
		return "", ErrDenied
	}
	due, _ := time.Parse(time.RFC3339, deadline)
	body := proposalBody(venue, slot)
	return r.postTask(ctx, sendKey, threadID, key, taskPost{state: "requested", deadline: due, body: body, proposal: body})
}

// ExecuteApproval records only a linked, local simulation receipt.
func (r *Registry) ExecuteApproval(ctx context.Context, sendKey, threadID, taskID, key, venue, slot string) (string, error) {
	if taskID == "" || !clientapi.ValidReservation(venue, slot) {
		return "", ErrDenied
	}
	return r.postTask(ctx, sendKey, threadID, key, taskPost{
		taskID: taskID, state: "completed", body: reservationReceipt, proposal: proposalBody(venue, slot),
	})
}

// Bind the exact retained action, participants, review and decision together.
// Check the old binding before each change. Erase it with the proposal.
func actionDigest(row dbgen.ReservationTask) []byte {
	h := sha256.New()
	for _, field := range []string{
		"reservation/v1", row.OwnerID, row.Handle, row.Project, row.ThreadID,
		row.SenderID, row.Requester, row.ExecutorID, row.Executor,
		row.ID, row.RequestKey, row.Body, strconv.FormatInt(row.AtNs, 10), strconv.FormatInt(row.DeadlineNs, 10),
		row.AcceptedID.String, row.ReviewKey, row.ReviewSender, row.ReviewThread, strconv.FormatInt(row.ReviewNs, 10),
		row.FinalID.String, row.ResultKey, row.ResultSender, row.ResultThread, strconv.FormatInt(row.ResultNs, 10),
		row.Decision, row.State,
	} {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(field))))
		h.Write([]byte(field))
	}
	return h.Sum(nil)
}

func bindAction(ctx context.Context, q *dbgen.Queries, id string) error {
	row, err := q.ReservationTaskByID(ctx, id)
	if err != nil {
		return err
	}
	return q.SetActionDigest(ctx, dbgen.SetActionDigestParams{ID: id, ActionDigest: actionDigest(row)})
}

// Forced closure can only end a requested or accepted action. Verify the
// previous binding before changing it, just as for explicit agent updates.
func bindClosedAction(ctx context.Context, q *dbgen.Queries, id, decision string) error {
	if decision == "" {
		return nil
	}
	row, err := q.ReservationTaskByID(ctx, id)
	if err != nil {
		return err
	}
	digest := actionDigest(row)
	row.State = "requested"
	if row.AcceptedID.Valid {
		row.State = "accepted"
	}
	if !bytes.Equal(row.ActionDigest, actionDigest(row)) {
		return errStore
	}
	return q.SetActionDigest(ctx, dbgen.SetActionDigestParams{ID: id, ActionDigest: digest})
}

func checkedApproval(row dbgen.ReservationTask) (Approval, bool) {
	var evidence string
	switch row.Decision {
	case "approved", "refused":
		evidence = "action_" + row.Decision
	case "withdrawn":
		evidence = "action_approved,action_withdrawn"
	}
	if row.Evidence != evidence || row.Linked == 0 || (row.Review != "" && row.Review != taskAccepted) ||
		(row.State == "completed" && row.Result != "" && row.Result != reservationReceipt) {
		return Approval{}, false
	}
	if row.Body == "" {
		return Approval{}, row.ActionDigest == nil && row.State != "requested" && row.State != "accepted"
	}
	// All three posts belong to one owner. A reply cannot expire before
	// a retained request unless the clock moved back when it was sent.
	if (row.AcceptedID.Valid && row.Review == "" && row.ReviewNs >= row.AtNs) ||
		(row.FinalID.Valid && row.Result == "" && row.ResultNs >= row.AtNs) {
		return Approval{}, false
	}
	venue, slot, ok := strings.Cut(strings.TrimPrefix(strings.TrimSuffix(row.Body, "."), proposalPrefix), " on ")
	deadline := time.Unix(0, row.DeadlineNs).UTC().Format(time.RFC3339)
	if !ok || !clientapi.ValidProposal(venue, slot, deadline) || proposalBody(venue, slot) != row.Body ||
		!bytes.Equal(actionDigest(row), row.ActionDigest) {
		return Approval{}, false
	}
	return Approval{
		ThreadID: row.ThreadID, TaskID: row.ID, Project: row.Project,
		From: address(row.Handle, row.Requester), Executor: address(row.Handle, row.Executor),
		Venue: venue, Slot: slot, Deadline: deadline, Status: row.Approval,
	}, true
}

func validateApprovals(ctx context.Context, q *dbgen.Queries) error {
	rows, err := q.StoredApprovals(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if _, ok := checkedApproval(row); !ok {
			return errStore
		}
	}
	return nil
}

// OwnerApprovals returns reviewed, retained proposals for this owner only.
func (r *Registry) OwnerApprovals(ctx context.Context, ownerToken string) ([]Approval, error) {
	var list []Approval
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		rows, err := q.OwnerApprovals(ctx, owner.ID)
		if err != nil {
			return err
		}
		list = make([]Approval, len(rows))
		for i, row := range rows {
			value, ok := checkedApproval(row)
			if !ok {
				return errStore
			}
			list[i] = value
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

func liveApproval(ctx context.Context, q *dbgen.Queries, contact dbgen.TaskContact, id string) (dbgen.ReservationTask, error) {
	row, err := q.ReservationTaskByID(ctx, id)
	if err != nil {
		return row, requiredRow(err)
	}
	if contact.Enabled == 0 || contact.BothSend == 0 || contact.ID != row.ThreadID ||
		contact.OwnerID != row.OwnerID || row.Body == "" || (row.AcceptedID.Valid && row.Review == "") {
		return row, ErrDenied
	}
	if _, ok := checkedApproval(row); !ok {
		return row, ErrDenied
	}
	return row, nil
}

// DecideApproval records a single owner decision. It never posts on behalf
// of the executor or consumes the remaining receipt slot.
func (r *Registry) DecideApproval(ctx context.Context, ownerToken, threadID, taskID, decision string) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		contact, err := q.TaskContactByID(ctx, threadID)
		if err != nil {
			return requiredRow(err)
		}
		if contact.OwnerID != owner.ID {
			return ErrDenied
		}
		row, err := liveApproval(ctx, q, contact, taskID)
		if err != nil {
			return err
		}
		now := r.retentionTime(ctx).UnixNano()
		if now >= row.DeadlineNs {
			return ErrDenied
		}
		change := dbgen.DecideApprovalParams{ID: row.ID, State: "stopped"}
		switch {
		case decision == "approve" && row.Approval == "pending":
			change.Decision, change.State = "approved", "accepted"
		case decision == "refuse" && row.Approval == "pending":
			change.Decision = "refused"
		case decision == "withdraw" && row.Approval == "approved":
			change.Decision = "withdrawn"
		default:
			return ErrDenied
		}
		if err := q.DecideApproval(ctx, change); err != nil {
			return err
		}
		if err := q.AppendEvent(ctx, dbgen.AppendEventParams{
			OwnerID: owner.ID, AtNs: now, Kind: "action_" + change.Decision,
			AgentID: row.ExecutorID, Name: row.Executor, Scope: row.ID,
		}); err != nil {
			return err
		}
		return bindAction(ctx, q, row.ID)
	})
}
