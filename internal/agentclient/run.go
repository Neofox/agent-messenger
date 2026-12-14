//go:build (linux && !android) || (darwin && !ios)

// Package agentclient implements terminal actions and sessions against a local dashboard.
package agentclient

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/sharing"
)

type summary struct {
	identity
	Code   string            `json:"comparisonCode"`
	Grants map[string]string `json:"grants,omitempty"`
}

func (p profile) summary() summary { return summary{identity: p.identity, Code: p.ID[4:20]} }

func (c client) status(p profile) (summary, error) {
	out := p.summary()
	out.Grants = make(map[string]string)
	var failed error
	for _, scope := range scopes {
		state := "active"
		if err := c.verify(context.Background(), p.identity, scope, p.Keys[scope]); err != nil {
			failed = err
			state = err.Error()
		}
		out.Grants[scope] = state
	}
	return out, failed
}

func (c command) claim(s *store, pass, invitation string) (any, error) {
	p, err := newProfile(c.args[0], c.port)
	if err != nil || s.save(p, pass) != nil {
		return nil, errProfile
	}
	d := p.digests()
	in := map[string]string{"address": p.Address, "invitation": invitation, "readDigest": d.Read, "sendDigest": d.Send, "listenDigest": d.Listen}
	var got identity
	// Never remove the prepared file. Even a failed exchange may have consumed the invitation.
	if err = c.post(context.Background(), "claim", "", in, &got); err != nil {
		return nil, err
	}
	if got != p.identity {
		return nil, errDenied
	}
	return p.summary(), nil
}

func (c command) execute(in *os.File, prompt io.Writer) (any, error) {
	ctx := context.Background()
	s, err := openStore(c.file)
	if err != nil {
		return nil, errProfile
	}
	defer s.Close()
	if (s.original == nil) != (c.action == "claim") {
		return nil, errProfile
	}
	pass, value, err := c.readInput(in, prompt)
	if err != nil {
		return nil, err
	}
	if c.action == "claim" {
		return c.claim(s, pass, value)
	}
	p, err := s.load(pass, c.port)
	if err != nil {
		return nil, err
	}
	switch c.action {
	case "status":
		return c.status(p)
	case "counts":
		return p.session().Call(ctx, "counts", nil)
	case "install":
		scope := c.args[0]
		for _, old := range p.Keys {
			if old == value {
				return nil, errInput
			}
		}
		if err = c.verify(ctx, p.identity, scope, value); err != nil {
			return nil, err
		}
		p.Keys[scope] = value
		if s.save(p, pass) != nil {
			return nil, errProfile
		}
		return p.summary(), nil
	}
	c.local = p.Address
	if c.action == "start" && !c.validPeer(c.args[0]) {
		return nil, errInput
	}
	if c.action == "group-start" && !c.validGroupPeers(c.args[2:]) {
		return nil, errInput
	}
	scope := clientapi.Scope(c.action)
	if scope == "" {
		return nil, errInput
	}
	key := p.Keys[scope]
	if err = c.verify(ctx, p.identity, scope, key); err != nil {
		return nil, err
	}
	switch c.action {
	case "threads":
		return c.threads(ctx, key)
	case "tasks":
		return c.tasks(ctx, key, c.args[0])
	case "task-inbox":
		return c.taskInbox(ctx, key, c.fields)
	case "approval-request":
		return c.appendMessage(ctx, c.action, key, c.fields)
	case "approval-execute":
		return c.taskReply(ctx, c.action, key, c.fields)
	case "task-request":
		return c.appendMessage(ctx, c.action, key, map[string]string{"threadId": c.args[0], "key": c.args[1], "deadline": c.args[2], "body": value})
	case "task-update":
		request := map[string]string{"threadId": c.args[0], "taskId": c.args[1], "key": c.args[2], "action": c.args[3]}
		if taskNeedsResult(c.args[3]) {
			request["result"] = value
		}
		return c.taskReply(ctx, c.action, key, request)
	case "groups":
		return c.groups(ctx, key)
	case "group-start":
		return c.appendMessage(ctx, c.action, key, clientapi.GroupProposal{Name: c.args[0], Key: c.args[1], Peers: c.args[2:]})
	case "group-send":
		request := map[string]string{"groupId": c.args[0], "audience": c.args[1], "key": c.args[2], "body": value}
		if len(c.args) == 4 {
			request["replyTo"] = c.args[3]
		}
		return c.appendMessage(ctx, c.action, key, request)
	case "group-read":
		return c.groupRead(ctx, key, c.args[0], c.args[1])
	case "group-ack", "group-unshare":
		return confirm(ctx, c.client, c.action, key, groupTarget{c.args[0], c.args[1]})
	case "group-shares":
		return c.groupShares(ctx, key, c.args[0])
	case "group-fetch":
		return c.groupDownload(ctx, key)
	case "start":
		return c.start(ctx, key, c.args[0], c.args[1], value)
	case "inbox":
		return c.inbox(ctx, key, c.fields)
	case "history", "group-inbox", "group-history":
		var anchor string
		if len(c.args) == 2 {
			anchor = c.args[1]
		}
		if c.action == "history" {
			return c.history(ctx, key, c.args[0], anchor)
		}
		return c.groupPage(ctx, c.action, key, c.args[0], anchor)
	case "ack", "unshare":
		return confirm(ctx, c.client, c.action, key, messageTarget{c.args[0], c.args[1]})
	case "read":
		return c.read(ctx, key, c.args[0], c.args[1])
	case "sent":
		return c.sent(ctx, key, c.args[0], c.args[1])
	case "share", "group-share":
		kind, name, files, err := captureSource(c.args[len(c.args)-1], c.file)
		if err != nil {
			return nil, err
		}
		if c.action == "group-share" {
			upload := sharing.GroupUpload{GroupID: c.args[0], Audience: c.args[1], Key: c.args[2], Kind: kind, Name: name, Files: files}
			if !sharing.ValidGroupUpload(upload) {
				return nil, errInput
			}
			return c.appendMessage(ctx, c.action, key, upload)
		}
		upload := sharing.Upload{ThreadID: c.args[0], Key: c.args[1], Kind: kind, Name: name, Files: files}
		if !sharing.ValidUpload(upload) {
			return nil, errInput
		}
		return c.appendMessage(ctx, "share", key, upload)
	case "shares":
		return c.shares(ctx, key, c.args[0])
	case "fetch":
		return c.download(ctx, key)
	case "send":
		return c.send(ctx, key, c.args[0], c.args[1], value, c.fields["replyTo"], c.fields["type"])
	default:
		return nil, errInput
	}
}

func (c command) groupDownload(ctx context.Context, key string) (any, error) {
	group, id := c.args[0], c.args[1]
	items, err := c.groupManifests(ctx, key, group)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id {
			return c.downloadSelection("groupId", item.Kind, item.Files, func(path string) ([]byte, string, error) {
				out, err := c.groupFetch(ctx, key, group, id, path)
				return out.Data, out.SHA256, err
			})
		}
	}
	return nil, errDenied
}

func (c command) download(ctx context.Context, key string) (any, error) {
	thread, id := c.args[0], c.args[1]
	items, err := c.manifests(ctx, key, thread)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id {
			return c.downloadSelection("threadId", item.Kind, item.Files, func(path string) ([]byte, string, error) {
				out, err := c.fetch(ctx, key, thread, id, path)
				return out.Data, out.SHA256, err
			})
		}
	}
	return nil, errDenied
}

// Keep the destination private to this process. Only publish once every
// requested file has matched the same manifest and passed a live fetch.
func (c command) downloadSelection(field, kind string, wanted []sharing.FileInfo, fetch func(string) ([]byte, string, error)) (any, error) {
	if len(c.args) == 4 {
		j := slices.IndexFunc(wanted, func(f sharing.FileInfo) bool { return f.Path == c.args[3] })
		if j < 0 {
			return nil, errInput
		}
		kind, wanted = "file", wanted[j:j+1]
	}
	files := make([]sharing.File, 0, len(wanted))
	total := 0
	for _, info := range wanted {
		data, digest, err := fetch(info.Path)
		if err != nil {
			return nil, err
		}
		if digest != info.SHA256 || len(data) != info.Size {
			return nil, errUnavailable
		}
		files = append(files, sharing.File{Path: info.Path, Data: data})
		total += info.Size
	}
	if err := saveDownload(c.args[2], c.file, kind, files); err != nil {
		return nil, err
	}
	return map[string]any{field: c.args[0], "id": c.args[1], "files": len(files), "bytes": total}, nil
}

// Watch and wait write only typed counts or a fixed error. Inherited stdout may not
// support deadlines. On a stalled consumer, return to main for process exit
// without issuing another request or attempting a second write.
func writeWatchLine(out io.Writer, result any) bool {
	data, err := json.Marshal(result)
	if err != nil {
		return false
	}
	data = append(data, '\n')
	done := make(chan bool, 1)
	go func() {
		n, err := out.Write(data)
		done <- err == nil && n == len(data)
	}()
	select {
	case ok := <-done:
		return ok
	case <-time.After(5 * time.Second):
		return false
	}
}

func (c command) watch(in *os.File, out, prompt io.Writer) int {
	once := c.action == "wait"
	pass, _, err := c.readInput(in, prompt)
	var session *Session
	if err == nil {
		session, err = loadSession(c.file, c.port, pass)
	}

	ctx := context.Background()
	var cursor string
	var last Counts
	for err == nil {
		var signal Signal
		signal, err = session.Wait(ctx, cursor)
		if err != nil {
			break
		}
		// The queue can change between Wait and Counts, then return to its
		// prior set before the next wait. Reconcile totals on idle timeouts
		// too, without printing duplicate lines for an unchanged snapshot.
		var counts Counts
		counts, err = session.Counts(ctx)
		if err != nil {
			break
		}
		if signal.Cursor == cursor && counts == last {
			continue
		}
		cursor, last = signal.Cursor, counts
		// Always advance the cursor, even if the delivery was cleared
		// between the listen signal and our read-authorized snapshot.
		if once && counts == (Counts{}) {
			continue
		}
		if !writeWatchLine(out, counts) {
			return 1
		}
		if once {
			return 0
		}
	}
	writeWatchLine(out, map[string]string{"error": err.Error()})
	return 1
}

// Run emits JSON lines. Only controlled errors and validated typed
// responses cross the output boundary, including on partial status failure.
func Run(args []string, in *os.File, out, prompt io.Writer) int {
	cmd, err := parse(args)
	if err == nil && (cmd.action == "watch" || cmd.action == "wait") {
		return cmd.watch(in, out, prompt)
	}
	var result any
	if err == nil {
		result, err = cmd.execute(in, prompt)
	}
	code := 0
	if err != nil {
		code = 1
		if result == nil {
			result = map[string]string{"error": err.Error()}
		}
	}
	line, err := JSONLine(result)
	if err != nil {
		return 1
	}
	if n, e := out.Write(line); e != nil || n != len(line) {
		return 1
	}
	return code
}

// JSONLine makes one JSON record safe for line-oriented terminal output.
// Preserve the original text for parsers but escape invisible controls.
func JSONLine(result any) ([]byte, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var line strings.Builder
	for _, r := range string(data) {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			fmt.Fprintf(&line, "\\u%04x", r)
		} else {
			line.WriteRune(r)
		}
	}
	line.WriteByte('\n')
	return []byte(line.String()), nil
}
