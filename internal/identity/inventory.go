package identity

import "context"

// AgentState describes an enrolled identity and its effective access.
type AgentState struct {
	ID, Name, Address, Status string
	Read, Send, Listen        bool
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
		agents[i] = AgentState{
			ID: row.ID, Name: row.Name, Address: address(owner.Handle, row.Name), Status: row.Status,
			Project: row.Project, ProjectPaused: row.ProjectPaused != 0,
			Read: row.ReadGrant != 0, Send: row.SendGrant != 0, Listen: row.ListenGrant != 0,
		}
	}
	return agents, nil
}
