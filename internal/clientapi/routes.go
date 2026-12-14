// Package clientapi defines the request rules shared by the local clients
// and the dashboard. The registry authorizes each operation independently.
package clientapi

// Scope returns the fixed grant for a route. Claim needs an invitation and
// identity checks the caller's requested scope. Neither has a default grant.
func Scope(route string) string {
	switch route {
	case "threads", "inbox", "history", "sent", "read", "ack", "counts", "shares", "fetch", "tasks", "task-inbox", "runner-item",
		"groups", "group-inbox", "group-history", "group-read", "group-ack", "group-shares", "group-fetch":
		return "read"
	case "start", "send", "share", "unshare", "task-request", "task-update", "approval-request", "approval-execute", "runner-reply",
		"group-start", "group-send", "group-share", "group-unshare":
		return "send"
	case "wait":
		return "listen"
	}
	return ""
}
