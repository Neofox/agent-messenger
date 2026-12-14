package identity

import "context"

// AgentState describes an enrolled identity and its effective access.
type AgentState struct {
	ID, Name, Address, Status string
	Read, Send, Listen        bool
	Remote, AutoReply         bool
	Project                   string
	ProjectPaused             bool
}

// Agents returns the authenticated owner's agents by name, including those
// with no access. Pending and disabled agents never have effective grants.
func (r *Registry) Agents(ctx context.Context, ownerToken string) ([]AgentState, error) {
	owner, err := lookupOwner(ctx, r.queries, ownerToken)
	if err != nil {
		return nil, err
	}
	rows, err := r.queries.OwnerAgents(ctx, owner.ID)
	if err != nil {
		return nil, storeError(err)
	}
	agents := make([]AgentState, len(rows))
	for i, row := range rows {
		remote := row.Remote != 0 && row.Status == "active"
		agents[i] = AgentState{
			Remote: row.Remote != 0, AutoReply: remote && row.AutoReply != 0,
			ID: row.ID, Name: row.Name, Address: address(owner.Handle, row.Name), Status: row.Status,
			Project: row.Project, ProjectPaused: row.ProjectPaused != 0,
			Read: remote || row.ReadGrant != 0, Send: remote || row.SendGrant != 0, Listen: remote || row.ListenGrant != 0,
		}
	}
	return agents, nil
}
