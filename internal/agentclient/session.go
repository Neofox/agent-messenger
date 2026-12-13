//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"syscall"

	"agent-messenger/internal/sharing"
)

// Session is a concurrent-safe snapshot of one terminal's messaging grants.
type Session struct {
	client           client
	who              identity
	readKey, sendKey string
}

// OpenSession unlocks an existing profile without contacting the dashboard.
// The caller owns pipe and must close it.
func OpenSession(file, address string, port int, pipe *os.File) (*Session, error) {
	if !addressPattern.MatchString(address) || !ValidPort(port) || pipe == nil || pipe.Fd() < 3 {
		return nil, errProfile
	}
	info, err := pipe.Stat()
	if err != nil || info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
		return nil, errProfile
	}
	pass, _, err := readInput("status", pipe, io.Discard)
	if err != nil {
		return nil, errProfile
	}
	s, err := openStoreWithLock(file, syscall.LOCK_SH)
	if err != nil {
		return nil, errProfile
	}
	defer s.Close()
	if s.original == nil {
		return nil, errProfile
	}
	p, err := s.load(pass, port)
	if err != nil || p.Address != address {
		return nil, errProfile
	}
	return &Session{
		client:  client{port: port, local: address},
		who:     p.identity,
		readKey: p.Keys["read"],
		sendKey: p.Keys["send"],
	}, nil
}

// IsInvalidInput reports whether Call rejected the operation or its arguments.
func IsInvalidInput(err error) bool { return errors.Is(err, errInput) }

// IsDenied reports whether Call failed an identity or access check.
func IsDenied(err error) bool { return errors.Is(err, errDenied) }

// InboxCount returns the number of queued direct messages after verifying read access.
func (s *Session) InboxCount(ctx context.Context) (int, error) {
	result, err := s.Call(ctx, "inbox", nil)
	if err != nil {
		return 0, err
	}
	inbox, ok := result.(messagePage[metadata])
	if !ok {
		return 0, errUnavailable
	}
	return len(inbox.Items) + inbox.Remaining, nil
}

// Call validates the entire operation before contacting the dashboard.
// JSON v2 rejects duplicate names and invalid UTF-8. Checking the exact
// number of fields alongside all required values closes each argument set.
func (s *Session) Call(ctx context.Context, name string, arguments []byte) (any, error) {
	var a map[string]string
	var upload any
	var proposal groupProposal
	if name != "share" && name != "group-share" && name != "group-start" && len(arguments) != 0 {
		if json.Unmarshal(arguments, &a) != nil || a == nil {
			return nil, errInput
		}
	}
	scope := "read"
	switch name {
	case "identity":
		scope = a["scope"]
		if len(a) != 1 || scope != "read" && scope != "send" {
			return nil, errInput
		}
	case "inbox":
		if !validInboxArgs(a) {
			return nil, errInput
		}
	case "threads", "groups":
		if len(a) != 0 {
			return nil, errInput
		}
	case "group-start":
		scope = "send"
		if json.Unmarshal(arguments, &proposal, json.RejectUnknownMembers(true)) != nil || !proposal.valid() || !s.client.validGroupPeers(proposal.Peers) {
			return nil, errInput
		}
	case "group-send":
		scope = "send"
		validShape := len(a) == 4 || len(a) == 5 && encoded(a["replyTo"], 16)
		if !validShape || !encoded(a["groupId"], 16) || !encoded(a["audience"], 16) || !retryID.MatchString(a["key"]) || !validText(a["body"]) {
			return nil, errInput
		}
	case "group-history", "group-inbox":
		cursor := "before"
		if name == "group-inbox" {
			cursor = "after"
		}
		if !encoded(a["groupId"], 16) || !(len(a) == 1 || len(a) == 2 && encoded(a[cursor], 16)) {
			return nil, errInput
		}
	case "group-shares":
		if len(a) != 1 || !encoded(a["groupId"], 16) {
			return nil, errInput
		}
	case "group-fetch":
		if len(a) != 3 || !encoded(a["groupId"], 16) || !encoded(a["id"], 16) || !sharing.ValidPath(a["path"]) {
			return nil, errInput
		}
	case "group-ack", "group-read", "group-unshare":
		if name == "group-unshare" {
			scope = "send"
		}
		if len(a) != 2 || !encoded(a["groupId"], 16) || !encoded(a["id"], 16) {
			return nil, errInput
		}
	case "history":
		if !encoded(a["threadId"], 16) || !(len(a) == 1 || len(a) == 2 && encoded(a["before"], 16)) {
			return nil, errInput
		}
	case "ack", "read", "sent":
		if len(a) != 2 || !encoded(a["threadId"], 16) || !encoded(a["id"], 16) {
			return nil, errInput
		}
	case "share", "group-share":
		scope = "send"
		var err error
		upload, err = inlineUpload(name, arguments)
		if err != nil {
			return nil, err
		}
	case "shares":
		if len(a) != 1 || !encoded(a["threadId"], 16) {
			return nil, errInput
		}
	case "fetch":
		if len(a) != 3 || !encoded(a["threadId"], 16) || !encoded(a["id"], 16) || !sharing.ValidPath(a["path"]) {
			return nil, errInput
		}
	case "unshare":
		scope = "send"
		if len(a) != 2 || !encoded(a["threadId"], 16) || !encoded(a["id"], 16) {
			return nil, errInput
		}
	case "start":
		scope = "send"
		if len(a) != 3 || !s.client.validPeer(a["peer"]) || !retryID.MatchString(a["key"]) || !validText(a["body"]) {
			return nil, errInput
		}
	case "send":
		scope = "send"
		validShape := len(a) == 3 || len(a) == 4 && encoded(a["replyTo"], 16)
		if !validShape || !encoded(a["threadId"], 16) || !retryID.MatchString(a["key"]) || !validText(a["body"]) {
			return nil, errInput
		}
	default:
		return nil, errInput
	}

	key := s.readKey
	if scope == "send" {
		key = s.sendKey
	}
	if key == "" {
		return nil, errDenied
	}
	c := s.client
	if err := c.verify(ctx, s.who, scope, key); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
		return c.groupConfirm(ctx, name, key, a["groupId"], a["id"])
	case "group-shares":
		return c.groupShares(ctx, key, a["groupId"])
	case "group-fetch":
		return c.inlineGroupFetch(ctx, key, a["groupId"], a["id"], a["path"])
	case "inbox":
		return c.inbox(ctx, key, a)
	case "history":
		return c.history(ctx, key, a["threadId"], a["before"])
	case "ack":
		return c.ack(ctx, key, a["threadId"], a["id"])
	case "read":
		return c.read(ctx, key, a["threadId"], a["id"])
	case "sent":
		return c.sent(ctx, key, a["threadId"], a["id"])
	case "start":
		return c.start(ctx, key, a["peer"], a["key"], a["body"])
	case "send":
		return c.send(ctx, key, a["threadId"], a["key"], a["body"], a["replyTo"])
	case "share", "group-share":
		return c.appendMessage(ctx, name, key, upload)
	case "shares":
		return c.shares(ctx, key, a["threadId"])
	case "fetch":
		return c.inlineFetch(ctx, key, a["threadId"], a["id"], a["path"])
	case "unshare":
		return c.confirm(ctx, "unshare", key, a["threadId"], a["id"])
	default:
		return nil, errInput
	}
}
