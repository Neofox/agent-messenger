package clientapi

// RunnerRequest selects the next pending draft source or rechecks one exact
// source. Tasks always require an explicit ID.
type RunnerRequest struct {
	ThreadID string `json:"threadId"`
	Mode     string `json:"mode"`
	ID       string `json:"id,omitempty"`
	After    string `json:"after,omitempty"`
}

func (r RunnerRequest) Valid() bool {
	if !ValidID(r.ThreadID) {
		return false
	}
	switch r.Mode {
	case "draft":
		if r.After != "" {
			return r.ID == "" && ValidID(r.After)
		}
		return r.ID == "" || ValidID(r.ID)
	case "task":
		return r.After == "" && ValidID(r.ID)
	}
	return false
}

// RunnerItem keeps the task deadline and source identifiers local. Only Body
// is untrusted input for the selected model turn.
type RunnerItem struct {
	ThreadID string `json:"threadId"`
	ID       string `json:"id"`
	Body     string `json:"body"`
	Deadline string `json:"deadline,omitempty"`
}
