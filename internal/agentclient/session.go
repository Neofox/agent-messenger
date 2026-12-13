//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"math"
	"os"
	"syscall"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/sharing"
)

// Session is a concurrent-safe snapshot of one terminal's messaging grants.
type Session struct {
	client                      client
	who                         identity
	readKey, sendKey, listenKey string
}

// OpenSession unlocks an existing profile without contacting the dashboard.
// The caller owns pipe and must close it.
func OpenSession(file, address string, port int, pipe *os.File) (*Session, error) {
	if !clientapi.ValidAddress(address) || !ValidPort(port) || pipe == nil || pipe.Fd() < 3 {
		return nil, errProfile
	}
	info, err := pipe.Stat()
	if err != nil || info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
		return nil, errProfile
	}
	pass, _, err := (command{action: "status"}).readInput(pipe, io.Discard)
	if err != nil {
		return nil, errProfile
	}
	session, err := loadSession(file, port, pass)
	if err != nil || session.who.Address != address {
		return nil, errProfile
	}
	return session, nil
}

func loadSession(file string, port int, pass string) (*Session, error) {
	s, err := openStoreWithLock(file, syscall.LOCK_SH)
	if err != nil {
		return nil, errProfile
	}
	defer s.Close()
	if s.original == nil {
		return nil, errProfile
	}
	p, err := s.load(pass, port)
	if err != nil {
		return nil, errProfile
	}
	return p.session(), nil
}

func (p profile) session() *Session {
	return &Session{
		client:    client{port: p.Port, local: p.Address},
		who:       p.identity,
		readKey:   p.Keys["read"],
		sendKey:   p.Keys["send"],
		listenKey: p.Keys["listen"],
	}
}

// IsInvalidInput reports whether Call rejected the operation or its arguments.
func IsInvalidInput(err error) bool { return errors.Is(err, errInput) }

// IsDenied reports whether Call failed an identity or access check.
func IsDenied(err error) bool { return errors.Is(err, errDenied) }

// authorize checks a single grant against this session's identity.
func (s *Session) authorize(ctx context.Context, scope string) (string, error) {
	var key string
	switch scope {
	case "read":
		key = s.readKey
	case "send":
		key = s.sendKey
	case "listen":
		key = s.listenKey
	default:
		return "", errInput
	}
	if key == "" {
		return "", errDenied
	}
	if err := s.client.verify(ctx, s.who, scope, key); err != nil {
		return "", err
	}
	return key, nil
}

// Counts is a snapshot of unacknowledged incoming deliveries.
type Counts struct {
	Direct int `json:"direct"`
	Group  int `json:"group"`
}

// Counts verifies read access without fetching any message metadata.
func (s *Session) Counts(ctx context.Context) (Counts, error) {
	key, err := s.authorize(ctx, clientapi.Scope("counts"))
	if err != nil {
		return Counts{}, err
	}
	var out struct {
		Direct *uint `json:"direct"`
		Group  *uint `json:"group"`
	}
	if err := s.client.post(ctx, "counts", key, struct{}{}, &out); err != nil {
		return Counts{}, err
	}
	if out.Direct == nil || out.Group == nil || *out.Direct > math.MaxInt || *out.Group > math.MaxInt {
		return Counts{}, errUnavailable
	}
	return Counts{Direct: int(*out.Direct), Group: int(*out.Group)}, nil
}

// Signal is a listen-only hint. Keep the opaque cursor local to the watcher.
type Signal struct {
	Pending bool   `json:"pending"`
	Cursor  string `json:"cursor"`
}

// Wait obtains the initial signal with an empty cursor. Subsequent calls
// return on change or after a bounded wait with the same cursor.
func (s *Session) Wait(ctx context.Context, cursor string) (Signal, error) {
	if cursor != "" && !clientapi.ValidToken(cursor) {
		return Signal{}, errInput
	}
	key, err := s.authorize(ctx, clientapi.Scope("wait"))
	if err != nil {
		return Signal{}, err
	}
	in := struct {
		Cursor string `json:"cursor,omitzero"`
	}{cursor}
	var out struct {
		Pending *bool  `json:"pending"`
		Cursor  string `json:"cursor"`
	}
	if err := s.client.post(ctx, "wait", key, in, &out); err != nil {
		return Signal{}, err
	}
	if out.Pending == nil || !clientapi.ValidToken(out.Cursor) {
		return Signal{}, errUnavailable
	}
	return Signal{Pending: *out.Pending, Cursor: out.Cursor}, nil
}

// Call validates the entire operation before contacting the dashboard.
// JSON v2 rejects duplicate names and invalid UTF-8. Checking the exact
// number of fields alongside all required values closes each argument set.
func (s *Session) Call(ctx context.Context, name string, arguments []byte) (any, error) {
	var a map[string]string
	var upload any
	var proposal clientapi.GroupProposal
	if name != "share" && name != "group-share" && name != "group-start" && len(arguments) != 0 {
		if json.Unmarshal(arguments, &a) != nil || a == nil {
			return nil, errInput
		}
	}
	scope := clientapi.Scope(name)
	switch name {
	case "identity":
		scope = a["scope"]
		if len(a) != 1 || scope != "read" && scope != "send" {
			return nil, errInput
		}
	case "inbox", "task-inbox":
		if !validInboxArgs(name, a) {
			return nil, errInput
		}
	case "threads", "groups", "counts":
		if len(a) != 0 {
			return nil, errInput
		}
		if name == "counts" {
			counts, err := s.Counts(ctx)
			if err != nil {
				return nil, err
			}
			return counts, nil
		}
	case "group-start":
		if json.Unmarshal(arguments, &proposal, json.RejectUnknownMembers(true)) != nil || !proposal.Valid() || !s.client.validGroupPeers(proposal.Peers) {
			return nil, errInput
		}
	case "group-send":
		validShape := len(a) == 4 || len(a) == 5 && clientapi.ValidID(a["replyTo"])
		if !validShape || !clientapi.ValidID(a["groupId"]) || !clientapi.ValidID(a["audience"]) || !clientapi.ValidMessage(a["key"], a["body"]) {
			return nil, errInput
		}
	case "group-history", "group-inbox":
		cursor := "before"
		if name == "group-inbox" {
			cursor = "after"
		}
		if !clientapi.ValidID(a["groupId"]) || !(len(a) == 1 || len(a) == 2 && clientapi.ValidID(a[cursor])) {
			return nil, errInput
		}
	case "group-shares":
		if len(a) != 1 || !clientapi.ValidID(a["groupId"]) {
			return nil, errInput
		}
	case "group-fetch":
		if len(a) != 3 || !clientapi.ValidID(a["groupId"]) || !clientapi.ValidID(a["id"]) || !sharing.ValidPath(a["path"]) {
			return nil, errInput
		}
	case "group-ack", "group-read", "group-unshare":
		if len(a) != 2 || !clientapi.ValidID(a["groupId"]) || !clientapi.ValidID(a["id"]) {
			return nil, errInput
		}
	case "history":
		if !clientapi.ValidID(a["threadId"]) || !(len(a) == 1 || len(a) == 2 && clientapi.ValidID(a["before"])) {
			return nil, errInput
		}
	case "ack", "read", "sent", "unshare":
		if len(a) != 2 || !clientapi.ValidID(a["threadId"]) || !clientapi.ValidID(a["id"]) {
			return nil, errInput
		}
	case "share", "group-share":
		var err error
		upload, err = inlineUpload(name, arguments)
		if err != nil {
			return nil, err
		}
	case "shares", "tasks":
		if len(a) != 1 || !clientapi.ValidID(a["threadId"]) {
			return nil, errInput
		}
	case "approval-request", "approval-execute":
		if !validApprovalArgs(name, a) {
			return nil, errInput
		}
	case "task-request":
		if len(a) != 4 || !clientapi.ValidID(a["threadId"]) || !validTaskDeadline(a["deadline"]) || !clientapi.ValidMessage(a["key"], a["body"]) {
			return nil, errInput
		}
	case "task-update":
		needsResult := taskNeedsResult(a["action"])
		if !validTaskUpdate(a["threadId"], a["taskId"], a["key"], a["action"]) ||
			needsResult && (len(a) != 5 || !clientapi.ValidText(a["result"])) || !needsResult && len(a) != 4 {
			return nil, errInput
		}
	case "fetch":
		if len(a) != 3 || !clientapi.ValidID(a["threadId"]) || !clientapi.ValidID(a["id"]) || !sharing.ValidPath(a["path"]) {
			return nil, errInput
		}
	case "start":
		if len(a) != 3 || !s.client.validPeer(a["peer"]) || !clientapi.ValidMessage(a["key"], a["body"]) {
			return nil, errInput
		}
	case "send":
		expected := 3
		if kind, ok := a["type"]; ok {
			if !clientapi.ValidTextType(kind) {
				return nil, errInput
			}
			expected++
		}
		if reply, ok := a["replyTo"]; ok {
			if !clientapi.ValidID(reply) {
				return nil, errInput
			}
			expected++
		}
		if len(a) != expected || !clientapi.ValidID(a["threadId"]) || !clientapi.ValidMessage(a["key"], a["body"]) {
			return nil, errInput
		}
	default:
		return nil, errInput
	}

	key, err := s.authorize(ctx, scope)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := s.client
	switch name {
	case "identity":
		return s.who, nil
	case "threads":
		return c.threads(ctx, key)
	case "groups":
		return c.groups(ctx, key)
	case "group-start":
		return c.appendMessage(ctx, name, key, proposal)
	case "group-send":
		return c.appendMessage(ctx, name, key, a)
	case "group-inbox":
		return c.groupPage(ctx, name, key, a["groupId"], a["after"])
	case "group-history":
		return c.groupPage(ctx, name, key, a["groupId"], a["before"])
	case "group-read":
		return c.groupRead(ctx, key, a["groupId"], a["id"])
	case "group-ack", "group-unshare":
		return confirm(ctx, c, name, key, groupTarget{a["groupId"], a["id"]})
	case "group-shares":
		return c.groupShares(ctx, key, a["groupId"])
	case "group-fetch":
		return c.inlineGroupFetch(ctx, key, a["groupId"], a["id"], a["path"])
	case "inbox":
		return c.inbox(ctx, key, a)
	case "history":
		return c.history(ctx, key, a["threadId"], a["before"])
	case "ack", "unshare":
		return confirm(ctx, c, name, key, messageTarget{a["threadId"], a["id"]})
	case "read":
		return c.read(ctx, key, a["threadId"], a["id"])
	case "sent":
		return c.sent(ctx, key, a["threadId"], a["id"])
	case "start":
		return c.start(ctx, key, a["peer"], a["key"], a["body"])
	case "send":
		return c.send(ctx, key, a["threadId"], a["key"], a["body"], a["replyTo"], a["type"])
	case "share", "group-share":
		return c.appendMessage(ctx, name, key, upload)
	case "shares":
		return c.shares(ctx, key, a["threadId"])
	case "tasks":
		return c.tasks(ctx, key, a["threadId"])
	case "task-inbox":
		return c.taskInbox(ctx, key, a)
	case "task-request", "approval-request":
		return c.appendMessage(ctx, name, key, a)
	case "task-update", "approval-execute":
		return c.taskReply(ctx, name, key, a)
	case "fetch":
		return c.inlineFetch(ctx, key, a["threadId"], a["id"], a["path"])
	default:
		return nil, errInput
	}
}
