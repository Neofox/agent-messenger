package dashboard

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"time"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/clientid"
	"agent-messenger/internal/identity"
	"agent-messenger/internal/inbox"
	"agent-messenger/internal/sharing"
)

func clientHeaders(r *http.Request) bool {
	markers := r.Header.Values("X-Agent-Client")
	if len(markers) != 1 || markers[0] != "1" || r.Response != nil {
		return false
	}
	for name := range r.Header {
		lower := strings.ToLower(name)
		switch lower {
		case "origin", "cookie", "referer", "x-owner-session", "x-owner-flow":
			return false
		}
		if strings.HasPrefix(lower, "sec-fetch-") {
			return false
		}
	}
	return true
}

func (h handler) client(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimPrefix(r.URL.Path, "/api/client/")
	if r.RequestURI != r.URL.Path {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if route != "claim" && route != "identity" && clientapi.Scope(route) == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !requireMethod(w, r, "POST") {
		return
	}
	if !clientHeaders(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	var token string
	auth := r.Header.Values("Authorization")
	if route == "claim" {
		if len(auth) != 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	} else {
		if len(auth) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ok bool
		token, ok = strings.CutPrefix(auth[0], "Bearer ")
		if !ok || !clientapi.ValidToken(token) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	limit := int64(4 << 10)
	if route == "share" || route == "group-share" {
		limit = sharing.MaxWire
	}
	data, status := readJSON(w, r, limit)
	var cmd clientCommand
	if status != 0 || len(r.Trailer) != 0 || !cmd.decode(route, data) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	result, err := h.service.runClient(r.Context(), token, cmd)
	switch {
	case errors.Is(err, identity.ErrDenied):
		w.WriteHeader(http.StatusForbidden)
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
	default:
		writeJSON(w, result)
	}
}

type clientCommand struct {
	route    string
	group    groupCommand
	task     taskCommand
	runner   clientapi.RunnerRequest
	reply    clientapi.RunnerReply
	approval struct {
		ThreadID string `json:"threadId"`
		TaskID   string `json:"taskId"`
		Key      string `json:"key"`
		Venue    string `json:"venue"`
		Slot     string `json:"slot"`
		Deadline string `json:"deadline"`
	}
	claim struct {
		Address    string `json:"address"`
		Invitation string `json:"invitation"`
		Read       string `json:"readDigest"`
		Send       string `json:"sendDigest"`
		Listen     string `json:"listenDigest"`
	}
	identity struct {
		Scope string `json:"scope"`
	}
	wait *struct {
		Cursor string `json:"cursor"`
	}
	inbox *struct {
		View  string `json:"view"`
		After string `json:"after"`
	}
	taskInbox *struct {
		After string `json:"after"`
	}
	history struct {
		ThreadID string `json:"threadId"`
		Before   string `json:"before"`
	}
	read struct {
		ThreadID string `json:"threadId"`
		ID       string `json:"id"`
	}
	upload sharing.Upload
	thread struct {
		ThreadID string `json:"threadId"`
	}
	fetch struct {
		ThreadID string `json:"threadId"`
		ID       string `json:"id"`
		Path     string `json:"path"`
	}
	start struct {
		Peer string `json:"peer"`
		Key  string `json:"key"`
		Body string `json:"body"`
	}
	send struct {
		Type     string `json:"type"`
		ThreadID string `json:"threadId"`
		Key      string `json:"key"`
		Body     string `json:"body"`
		ReplyTo  string `json:"replyTo"`
	}
}

// Only an omitted maxDepth may decode to zero in draft and task modes.
var runnerFields = json.WithUnmarshalers(json.JoinUnmarshalers(stringField, json.UnmarshalFunc(func(data []byte, dst *int) error {
	if json.Unmarshal(data, dst) != nil || *dst == 0 {
		return ErrInvalidAction
	}
	return nil
})))

func (c *clientCommand) decode(route string, data []byte) bool {
	decode := func(dst any) bool {
		return json.Unmarshal(data, dst, json.RejectUnknownMembers(true), nonEmptyStrings) == nil
	}
	c.route = route
	switch route {
	case "claim":
		if !decode(&c.claim) || c.claim.Address == "" || !clientapi.ValidToken(c.claim.Invitation) {
			return false
		}
		_, err := c.digests().ID()
		return err == nil
	case "identity":
		return decode(&c.identity) && (c.identity.Scope == "read" || c.identity.Scope == "send" || c.identity.Scope == "listen")
	case "inbox":
		if !decode(&c.inbox) || c.inbox == nil {
			return false
		}
		if c.inbox.View == "" {
			c.inbox.View = "all"
		}
		return inbox.ValidView(c.inbox.View) && (c.inbox.After == "" || clientapi.ValidID(c.inbox.After))
	case "wait":
		return decode(&c.wait) && c.wait != nil && (c.wait.Cursor == "" || clientapi.ValidToken(c.wait.Cursor))
	case "counts", "threads", "groups":
		var empty *struct{}
		return decode(&empty) && empty != nil
	case "group-share":
		return json.Unmarshal(data, &c.group.upload, json.RejectUnknownMembers(true)) == nil && sharing.ValidGroupUpload(c.group.upload)
	case "share":
		return json.Unmarshal(data, &c.upload, json.RejectUnknownMembers(true)) == nil && sharing.ValidUpload(c.upload)
	case "task-inbox":
		return decode(&c.taskInbox) && c.taskInbox != nil && (c.taskInbox.After == "" || clientapi.ValidID(c.taskInbox.After))
	case "runner-item":
		return json.Unmarshal(data, &c.runner, json.RejectUnknownMembers(true), runnerFields) == nil && c.runner.Valid()
	case "runner-reply":
		return decode(&c.reply) && c.reply.Valid()
	case "approval-request", "approval-execute":
		a := &c.approval
		if !decode(a) || !clientapi.ValidID(a.ThreadID) || !clientapi.ValidRetryKey(a.Key) {
			return false
		}
		if route == "approval-request" {
			return a.TaskID == "" && clientapi.ValidProposal(a.Venue, a.Slot, a.Deadline)
		}
		return a.Deadline == "" && clientapi.ValidID(a.TaskID) && clientapi.ValidReservation(a.Venue, a.Slot)
	case "task-request", "task-update":
		return c.task.decode(route, decode)
	case "tasks", "shares":
		return decode(&c.thread) && clientapi.ValidID(c.thread.ThreadID)
	case "fetch":
		return decode(&c.fetch) && clientapi.ValidID(c.fetch.ThreadID) && clientapi.ValidID(c.fetch.ID) && sharing.ValidPath(c.fetch.Path)
	case "history":
		return decode(&c.history) && clientapi.ValidID(c.history.ThreadID) &&
			(c.history.Before == "" || clientapi.ValidID(c.history.Before))
	case "unshare", "sent":
		return decode(&c.read) && clientapi.ValidID(c.read.ThreadID) && clientapi.ValidID(c.read.ID)
	case "read", "ack":
		return decode(&c.read) && c.read.ThreadID != "" && c.read.ID != ""
	case "start":
		return decode(&c.start) && c.start.Peer != "" && clientapi.ValidMessage(c.start.Key, c.start.Body)
	case "send":
		c.send.Type = "message"
		return decode(&c.send) && clientapi.ValidTextType(c.send.Type) && c.send.ThreadID != "" && clientapi.ValidMessage(c.send.Key, c.send.Body)
	}
	return c.group.decode(route, decode)
}

func (c *clientCommand) digests() clientid.Digests {
	return clientid.Digests{Read: c.claim.Read, Send: c.claim.Send, Listen: c.claim.Listen}
}

// The metadata type has no body field, even when a future registry call
// supplies one. Only a successful single-message read can include text.
type clientMetadata struct {
	Attachment string    `json:"attachment,omitempty"`
	Origin     string    `json:"origin"`
	Kind       string    `json:"kind"`
	Type       string    `json:"type"`
	ThreadID   string    `json:"threadId"`
	ID         string    `json:"id"`
	From       string    `json:"from"`
	At         time.Time `json:"at"`
	ReplyTo    string    `json:"replyTo"`
}

func metadata(m identity.ClientMessage) clientMetadata {
	return clientMetadata{
		Origin: m.Origin, Kind: m.Kind, Type: m.Type, ThreadID: m.ThreadID, ID: m.ID,
		From: m.From, At: m.At, ReplyTo: m.ReplyTo, Attachment: m.Attachment,
	}
}

// History names both endpoints. It has no inbox classification or read state.
type historyEntry struct {
	ThreadID   string    `json:"threadId"`
	ID         string    `json:"id"`
	From       string    `json:"from"`
	To         string    `json:"to"`
	Kind       string    `json:"kind"`
	Type       string    `json:"type"`
	At         time.Time `json:"at"`
	ReplyTo    string    `json:"replyTo"`
	Attachment string    `json:"attachment,omitempty"`
}

func historyMetadata(m identity.HistoryItem) historyEntry {
	return historyEntry{
		ThreadID: m.ThreadID, ID: m.ID, From: m.From, To: m.To,
		Kind: m.Kind, Type: m.Type, At: m.At, ReplyTo: m.ReplyTo, Attachment: m.Attachment,
	}
}

type clientPage[T any] struct {
	Items     []T    `json:"items"`
	Remaining int    `json:"remaining"`
	Next      string `json:"next,omitempty"`
}

// Live approval receipts have neither a message target nor an acknowledgement.
type contactReceipt struct {
	Kind     string `json:"kind"`
	ThreadID string `json:"threadId"`
	Peer     string `json:"peer"`
}

func (s *Service) clientInbox(ctx context.Context, token, view, after string) (any, error) {
	if view == "system" {
		page, err := s.registry.ClientNotices(ctx, token, after)
		if err != nil {
			return nil, err
		}
		items := make([]contactReceipt, len(page.Items))
		for i, n := range page.Items {
			items[i] = contactReceipt{Kind: "contact_approved", ThreadID: n.ThreadID, Peer: n.Peer}
		}
		return clientPage[contactReceipt]{items, page.Remaining, page.Next}, nil
	}
	page, err := s.registry.ClientInbox(ctx, token, view, after)
	if err != nil {
		return nil, err
	}
	items := make([]clientMetadata, len(page.Items))
	for i, m := range page.Items {
		items[i] = metadata(m)
	}
	return clientPage[clientMetadata]{items, page.Remaining, page.Next}, nil
}

type clientLink struct {
	ThreadID string `json:"threadId"`
	Peer     string `json:"peer"`
	State    string `json:"state"`
}

func (s *Service) runClient(ctx context.Context, token string, c clientCommand) (any, error) {
	if c.route == "wait" {
		return s.waitInbox(ctx, token, c.wait.Cursor)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.runClientLocked(ctx, token, c)
	if err == nil {
		switch c.route {
		case "approval-request", "approval-execute", "task-request", "task-update", "runner-reply", "send", "share", "ack", "group-send", "group-share", "group-ack":
			s.notifyInboxLocked()
		}
	}
	return result, err
}

func (s *Service) runClientLocked(ctx context.Context, token string, c clientCommand) (any, error) {
	if c.route == "counts" {
		return s.registry.InboxCounts(ctx, token)
	}
	if c.route == "claim" {
		agent, err := s.registry.ClaimClient(ctx, c.claim.Invitation, c.claim.Address, c.digests())
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": agent.ID, "address": agent.Address}, nil
	}
	scope := clientapi.Scope(c.route)
	if c.route == "identity" {
		scope = c.identity.Scope
	}
	agent, err := s.registry.Authenticate(ctx, token, scope)
	if err != nil {
		return nil, err
	}
	if !clientid.Valid(agent.ID) {
		return nil, identity.ErrDenied
	}
	switch c.route {
	case "tasks":
		return s.registry.ClientTasks(ctx, token, c.thread.ThreadID)
	case "task-inbox":
		return s.registry.ClientTaskInbox(ctx, token, c.taskInbox.After)
	case "runner-item":
		items, err := s.registry.ClientRunnerItem(ctx, token, c.runner)
		if err != nil {
			return nil, err
		}
		return map[string][]clientapi.RunnerItem{"items": items}, nil
	case "runner-reply":
		id, err := s.registry.ClientRunnerReply(ctx, token, c.reply)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "approval-request", "approval-execute":
		a := c.approval
		var id string
		if c.route == "approval-request" {
			id, err = s.registry.RequestApproval(ctx, token, a.ThreadID, a.Key, a.Venue, a.Slot, a.Deadline)
		} else {
			id, err = s.registry.ExecuteApproval(ctx, token, a.ThreadID, a.TaskID, a.Key, a.Venue, a.Slot)
		}
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "task-request":
		task := c.task.request
		id, err := s.registry.RequestTask(ctx, token, task.ThreadID, task.Key, task.Deadline, task.Body)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "task-update":
		update := c.task.update
		id, err := s.registry.UpdateTask(ctx, token, update.ThreadID, update.TaskID, update.Key, update.Action, update.Result)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "identity":
		return map[string]string{"id": agent.ID, "address": agent.Address}, nil
	case "start":
		link, err := s.registry.ClientStart(ctx, token, c.start.Peer, c.start.Key, c.start.Body)
		if err != nil {
			return nil, err
		}
		return clientLink(link), nil
	case "threads":
		links, err := s.registry.ClientThreads(ctx, token)
		if err != nil {
			return nil, err
		}
		items := make([]clientLink, len(links))
		for i, link := range links {
			items[i] = clientLink(link)
		}
		return map[string][]clientLink{"items": items}, nil
	case "inbox":
		return s.clientInbox(ctx, token, c.inbox.View, c.inbox.After)
	case "history":
		page, err := s.registry.ClientHistory(ctx, token, c.history.ThreadID, c.history.Before)
		if err != nil {
			return nil, err
		}
		items := make([]historyEntry, len(page.Items))
		for i, m := range page.Items {
			items[i] = historyMetadata(m)
		}
		return clientPage[historyEntry]{items, page.Remaining, page.Next}, nil
	case "sent":
		m, err := s.registry.ClientSent(ctx, token, c.read.ThreadID, c.read.ID)
		if err != nil {
			return nil, err
		}
		return struct {
			historyEntry
			Body string `json:"body"`
		}{historyMetadata(m.HistoryItem), m.Body}, nil
	case "share":
		id, err := s.registry.Share(ctx, token, c.upload)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	case "shares":
		items, err := s.registry.Shares(ctx, token, c.thread.ThreadID)
		if err != nil {
			return nil, err
		}
		return map[string][]sharing.Manifest{"items": items}, nil
	case "fetch":
		return s.registry.Fetch(ctx, token, c.fetch.ThreadID, c.fetch.ID, c.fetch.Path)
	case "unshare":
		if err := s.registry.Unshare(ctx, token, c.read.ThreadID, c.read.ID); err != nil {
			return nil, err
		}
		return c.read, nil
	case "ack":
		if err := s.registry.ClientAck(ctx, token, c.read.ThreadID, c.read.ID); err != nil {
			return nil, err
		}
		return c.read, nil
	case "read":
		m, err := s.registry.ClientRead(ctx, token, c.read.ThreadID, c.read.ID)
		if err != nil {
			return nil, err
		}
		return struct {
			clientMetadata
			Body string `json:"body"`
		}{metadata(m), m.Body}, nil
	case "send":
		id, err := s.registry.SendTypedDirect(ctx, token, c.send.ThreadID, c.send.Key, c.send.Body, c.send.ReplyTo, c.send.Type)
		if err != nil {
			return nil, err
		}
		return map[string]string{"id": id}, nil
	}
	return s.runGroup(ctx, token, c.route, c.group)
}
