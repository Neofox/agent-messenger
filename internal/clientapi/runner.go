package clientapi

const MaxReplyDepth = 4

func validReplyDepth(depth int) bool { return depth >= 1 && depth <= MaxReplyDepth }

// RunnerRequest selects the next pending source or rechecks one exact
// source. Tasks always require an explicit ID.
type RunnerRequest struct {
	ThreadID string `json:"threadId"`
	Mode     string `json:"mode"`
	ID       string `json:"id,omitempty"`
	After    string `json:"after,omitempty"`
	MaxDepth int    `json:"maxDepth,omitzero"`
}

func (r RunnerRequest) Valid() bool {
	if !ValidID(r.ThreadID) || (r.Mode != "reply" && r.MaxDepth != 0) {
		return false
	}
	switch r.Mode {
	case "reply":
		if !validReplyDepth(r.MaxDepth) {
			return false
		}
		fallthrough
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

// RunnerReply binds a send to one exact source and the terminal's current
// read and listen grants. The server derives the actual reply depth.
type RunnerReply struct {
	ThreadID     string `json:"threadId"`
	ID           string `json:"id"`
	Body         string `json:"body"`
	ReadDigest   string `json:"readDigest"`
	ListenDigest string `json:"listenDigest"`
	MaxDepth     int    `json:"maxDepth"`
}

func (r RunnerReply) Valid() bool {
	return ValidID(r.ThreadID) && ValidID(r.ID) && ValidText(r.Body) && validReplyDepth(r.MaxDepth) &&
		ValidToken(r.ReadDigest) && ValidToken(r.ListenDigest) && r.ReadDigest != r.ListenDigest
}
