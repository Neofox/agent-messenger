package identity

import (
	"context"
	"time"

	"agent-messenger/internal/identity/dbgen"
)

// AutomationLimits applies to this owner's agents. Shared rooms use the
// tighter of their owners' turn and rapid speaker-change limits.
type AutomationLimits struct {
	Messages   int64 `json:"messages"`
	Turns      int64 `json:"turns"`
	Burst      int64 `json:"burst"`
	Executions int64 `json:"executions"`
}

func (l AutomationLimits) Valid() bool {
	return l.Messages >= 1 && l.Messages <= 10000 && l.Turns >= 1 && l.Turns <= 10000 &&
		l.Burst >= 1 && l.Burst <= 100 && l.Executions >= 1 && l.Executions <= 1000
}

type Automation struct {
	Limits  AutomationLimits   `json:"limits"`
	Targets []AutomationTarget `json:"targets"`
}

// Stopped is the owner's direct stop on this target. Blocked also reflects
// other stops on a room, without identifying another owner's decisions.
type AutomationTarget struct {
	Scope   string `json:"scope"`
	Target  string `json:"target"`
	Label   string `json:"label"`
	Stopped bool   `json:"stopped"`
	Blocked bool   `json:"blocked"`
	Used    int64  `json:"used"`
}

func (r *Registry) Automation(ctx context.Context, ownerToken string) (Automation, error) {
	var result Automation
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		limits, err := q.OwnerLimits(ctx, owner.ID)
		if err != nil {
			return err
		}
		result.Limits = AutomationLimits{Messages: limits.Messages, Turns: limits.Turns, Burst: limits.Burst, Executions: limits.Executions}
		rows, err := q.AutomationTargets(ctx, owner.ID)
		if err != nil {
			return err
		}
		now := r.retentionTime(ctx).UnixNano()
		cutoff := now - int64(time.Hour)
		result.Targets = make([]AutomationTarget, len(rows))
		for i, row := range rows {
			target := AutomationTarget{Scope: row.Scope, Target: row.Target, Label: row.Label, Stopped: row.Stopped != 0, Blocked: row.Blocked != 0}
			switch row.Scope {
			case "agent":
				var usage dbgen.SenderAllowanceRow
				usage, err = q.SenderAllowance(ctx, dbgen.SenderAllowanceParams{SenderID: row.Target, Cutoff: cutoff})
				target.Used = usage.Sent
			case "project":
				target.Used, err = q.ExecutionCount(ctx, dbgen.ExecutionCountParams{OwnerID: owner.ID, Project: row.Target, AtNs: cutoff})
			default:
				var usage speakerUsage
				usage, err = recentTurns(ctx, q, row.Scope, row.Target, now)
				target.Used = usage.turns
			}
			if err != nil {
				return err
			}
			result.Targets[i] = target
		}
		return nil
	})
	if err != nil {
		return Automation{}, err
	}
	return result, nil
}

func (r *Registry) SetAutomationLimits(ctx context.Context, ownerToken string, limits AutomationLimits) error {
	if !limits.Valid() {
		return ErrDenied
	}
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		n, err := q.SetOwnerLimits(ctx, dbgen.SetOwnerLimitsParams{OwnerID: owner.ID, Messages: limits.Messages, Turns: limits.Turns, Burst: limits.Burst, Executions: limits.Executions})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		return r.appendEvent(ctx, q, owner.ID, Event{Kind: "automation_limits_changed"})
	})
}

// Halt new deliveries in both directions and end open work permanently.
// Lifting one stop never clears a different owner, project or member's stop.
func (r *Registry) SetAutomationStop(ctx context.Context, ownerToken, scope, target string, stop bool) error {
	return r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		label, err := q.AutomationTargetLabel(ctx, dbgen.AutomationTargetLabelParams{OwnerID: owner.ID, Scope: scope, Target: target})
		if err != nil {
			return requiredRow(err)
		}
		event := Event{Kind: "automation_resumed", Scope: scope + " · " + label}
		if scope == "agent" {
			event.AgentID = target
		}
		var n int64
		if stop {
			event.Kind = "automation_stopped"
			n, err = q.StopAutomation(ctx, dbgen.StopAutomationParams{OwnerID: owner.ID, Scope: scope, Target: target})
		} else {
			n, err = q.ResumeAutomation(ctx, dbgen.ResumeAutomationParams{OwnerID: owner.ID, Scope: scope, Target: target})
		}
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrDenied
		}
		if stop && scope != "group" {
			threads, err := q.StoppedTaskThreads(ctx, owner.ID)
			if err != nil {
				return err
			}
			for _, id := range threads {
				if err := stopTasks(ctx, q, dbgen.StopTasksParams{ThreadID: id}); err != nil {
					return err
				}
			}
		}
		return r.appendEvent(ctx, q, owner.ID, event)
	})
}

type speakerUsage struct {
	last           string
	turns, changes int64
}

// A turn is an uninterrupted run of posts by one sender. Order by committed
// position, including still-charged rows after a backward clock adjustment.
func recentTurns(ctx context.Context, q *dbgen.Queries, scope, room string, now int64) (speakerUsage, error) {
	rows, err := q.RecentSpeakers(ctx, dbgen.RecentSpeakersParams{Scope: scope, Room: room, AtNs: now - int64(time.Hour)})
	if err != nil {
		return speakerUsage{}, err
	}
	var usage speakerUsage
	for _, post := range rows {
		if post.SenderID != usage.last {
			if usage.last != "" && post.AtNs > now-int64(30*time.Second) {
				usage.changes++
			}
			usage.turns++
			usage.last = post.SenderID
		}
	}
	return usage, nil
}

func runningRoom(ctx context.Context, q *dbgen.Queries, scope, room string) (dbgen.AutomationRoomRow, error) {
	controls, err := q.AutomationRoom(ctx, dbgen.AutomationRoomParams{Scope: scope, Room: room})
	return controls, requiredRow(err)
}

// Called under the same immediate transaction as insertion. Derive the
// rolling counters from committed deliveries, even after a new process,
// new credentials, changes to limits or removing an attachment.
func allowPost(ctx context.Context, q *dbgen.Queries, scope, room, sender string, now int64, execution bool) error {
	controls, err := runningRoom(ctx, q, scope, room)
	if err != nil {
		return err
	}
	if err := allowSender(ctx, q, sender, now, execution); err != nil {
		return err
	}
	usage, err := recentTurns(ctx, q, scope, room, now)
	if err != nil {
		return err
	}
	if usage.last != sender && (usage.turns >= controls.Turns || usage.changes >= controls.Burst) {
		return ErrDenied
	}
	return nil
}

func allowSender(ctx context.Context, q *dbgen.Queries, sender string, now int64, execution bool) error {
	cutoff := now - int64(time.Hour)
	agent, err := q.SenderAllowance(ctx, dbgen.SenderAllowanceParams{SenderID: sender, Cutoff: cutoff})
	if err != nil {
		return requiredRow(err)
	}
	if agent.Sent >= agent.Messages {
		return ErrDenied
	}
	if execution {
		count, err := q.ExecutionCount(ctx, dbgen.ExecutionCountParams{OwnerID: agent.OwnerID, Project: agent.Project, AtNs: cutoff})
		if err != nil {
			return err
		}
		if count >= agent.Executions {
			return ErrDenied
		}
	}
	return nil
}

func createDirect(ctx context.Context, q *dbgen.Queries, post dbgen.CreateDirectMessageParams, execution bool) error {
	if err := allowPost(ctx, q, "thread", post.ThreadID, post.SenderID, post.AtNs, execution); err != nil {
		return err
	}
	return q.CreateDirectMessage(ctx, post)
}
