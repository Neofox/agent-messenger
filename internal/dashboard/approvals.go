package dashboard

import (
	"context"
	"embed"
	"encoding/json/v2"
	"net/http"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/identity"
)

//go:embed approvals/index.html approvals/page.css approvals/page.js
var approvalAssets embed.FS

type approvalDecision struct {
	Version  int64  `json:"version"`
	ThreadID string `json:"threadId"`
	TaskID   string `json:"taskId"`
	Decision string `json:"decision"`
}

type approvalQueue struct {
	Owner     string              `json:"owner"`
	Version   int64               `json:"version"`
	Approvals []identity.Approval `json:"approvals"`
}

func readDecision(w http.ResponseWriter, r *http.Request) (*approvalDecision, int) {
	switch r.Method {
	case "GET":
		return nil, 0
	case "POST":
	default:
		w.Header().Set("Allow", "GET, POST")
		return nil, http.StatusMethodNotAllowed
	}
	data, status := readJSON(w, r, 4<<10)
	if status != 0 {
		return nil, status
	}
	var d approvalDecision
	if json.Unmarshal(data, &d, json.RejectUnknownMembers(true), nonEmptyStrings) != nil ||
		d.Version < 1 || !clientapi.ValidID(d.ThreadID) || !clientapi.ValidID(d.TaskID) {
		return nil, http.StatusBadRequest
	}
	switch d.Decision {
	case "approve", "refuse", "withdraw":
		return &d, 0
	default:
		return nil, http.StatusBadRequest
	}
}

// The bound owner and service locks cover the version check, decision and
// readback. Share a single expiry cutoff with the rest of this operation.
func (s *Service) approvalsLocked(ctx context.Context, owner string, d *approvalDecision) (approvalQueue, error) {
	ctx = s.registry.WithRetentionTime(ctx)
	token := s.tokens[owner]
	if d != nil {
		version, err := s.registry.AuditVersion(ctx, token)
		if err != nil {
			return approvalQueue{}, err
		}
		if version != d.Version {
			return approvalQueue{}, ErrStale
		}
		if err := s.registry.DecideApproval(ctx, token, d.ThreadID, d.TaskID, d.Decision); err != nil {
			return approvalQueue{}, err
		}
	}
	items, err := s.registry.OwnerApprovals(ctx, token)
	if err != nil {
		return approvalQueue{}, err
	}
	version, err := s.registry.AuditVersion(ctx, token)
	return approvalQueue{Owner: owner, Version: version, Approvals: items}, err
}
