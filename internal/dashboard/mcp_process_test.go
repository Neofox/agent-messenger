//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpProfile struct {
	dir, file, address, port, pass, id string
}

// The real CLI creates the encrypted profile and installs replacement keys.
// Keep both inputs on a private stdin pipe and all command output out of logs.
func (p mcpProfile) cli(t *testing.T, ctx context.Context, action, arg, secret string) string {
	t.Helper()
	cmd := exec.CommandContext(ctx, filepath.Join(p.dir, "agent"), "-profile", p.file, "-port", p.port, action, arg)
	cmd.Stdin = strings.NewReader(p.pass + "\n" + secret + "\n")
	data, err := cmd.Output()
	var got struct{ ID, Address string }
	if err != nil || json.Unmarshal(data, &got) != nil || got.Address != p.address || got.ID == "" {
		t.Fatalf("terminal %s failed", action)
	}
	return got.ID
}

type mcpHost struct {
	t       *testing.T
	ctx     context.Context
	session *mcp.ClientSession
	close   func()
}

func (p mcpProfile) unlockPipe(t *testing.T) *os.File {
	t.Helper()
	return credentialPipe(t, p.pass)
}

func credentialPipe(t *testing.T, line string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal("create credential pipe")
	}
	_, err = w.WriteString(line + "\n")
	if w.Close() != nil || err != nil {
		r.Close()
		t.Fatal("supply credential input")
	}
	return r
}

// Keep host data and credentials on separate pipes. Compare the complete
// response without writing either stream to the test log, even on failure.
func (p mcpProfile) checkInbox(t *testing.T, ctx context.Context, source, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	r := p.unlockPipe(t)
	defer r.Close()
	cmd := exec.CommandContext(ctx, filepath.Join(p.dir, "agent-mcp"), "session-start", "-profile", p.file, "-address", p.address, "-port", p.port)
	cmd.ExtraFiles = []*os.File{r}
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","source":"` + source + `","session_id":"synthetic private event"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if cmd.Run() != nil || stderr.Len() != 0 || stdout.String() != want+"\n" {
		t.Fatalf("%s did not return only the expected inbox notice", source)
	}
}

func (p mcpProfile) launch(t *testing.T, ctx context.Context, version string) mcpHost {
	t.Helper()
	r := p.unlockPipe(t)
	defer r.Close()
	cmd := exec.CommandContext(ctx, filepath.Join(p.dir, "agent-mcp"), "-profile", p.file, "-port", p.port, "-address", p.address)
	cmd.ExtraFiles = []*os.File{r}
	client := mcp.NewClient(&mcp.Implementation{Name: "rehearsal", Version: "1"}, &mcp.ClientOptions{Logger: slog.New(slog.DiscardHandler)})
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 2 * time.Second}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal("MCP connection failed")
	}
	stop := sync.OnceFunc(func() {
		if session.Close() != nil {
			t.Error("MCP process failed to exit cleanly")
		}
	})
	t.Cleanup(stop)
	if version == "" {
		version = "2026-07-28"
	}
	if session.InitializeResult().ProtocolVersion != version {
		t.Fatal("unexpected protocol negotiation")
	}
	list, err := session.ListTools(ctx, nil)
	if err != nil || list.NextCursor != "" {
		t.Fatal("tool discovery failed")
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"ack", "approval-execute", "approval-request", "counts", "fetch", "group-ack", "group-fetch", "group-history", "group-inbox", "group-read", "group-send", "group-share", "group-shares", "group-start", "group-unshare", "groups", "history", "identity", "inbox", "read", "send", "sent", "share", "shares", "start", "task-inbox", "task-request", "task-update", "tasks", "threads", "unshare"}) {
		t.Fatal("unexpected tool set")
	}
	h := mcpHost{t, ctx, session, stop}
	for _, scope := range []string{"read", "send"} {
		who := h.call("identity", mcpArgs{"scope": scope})
		if who.Address != p.address || who.ID != p.id {
			t.Fatal("adapter used another identity")
		}
	}
	return h
}

type mcpArgs map[string]string
type mcpResult struct {
	Deadline, Latest, NextActor, NextAction, Approval           string
	Enabled                                                     bool
	Direct, Group                                               int
	GroupID, Audience, Project                                  string
	Members                                                     []string
	Unread                                                      int
	Kind, Origin, Type                                          string
	Next                                                        string
	Remaining                                                   int
	ID, Address, ThreadID, Peer, State, Body, ReplyTo, From, To string
	Items, Files                                                []mcpResult
	Attachment, Path, Name, Data, Text, SHA256                  string
	Size                                                        int
}

func (h mcpHost) invoke(name string, args any) *mcp.CallToolResult {
	h.t.Helper()
	p := &mcp.CallToolParams{Name: name}
	if args != nil {
		p.Arguments = args
	}
	r, err := h.session.CallTool(h.ctx, p)
	if err != nil || len(r.Content) != 1 {
		h.t.Fatalf("%s protocol failure", name)
	}
	return r
}

func (h mcpHost) denied(name string, args any) {
	h.t.Helper()
	r := h.invoke(name, args)
	text, ok := r.Content[0].(*mcp.TextContent)
	if !r.IsError || r.StructuredContent != nil || !ok || text.Text != "Operation denied" {
		h.t.Fatalf("expected %s denial", name)
	}
}

func (h mcpHost) call(name string, args any) mcpResult {
	h.t.Helper()
	r := h.invoke(name, args)
	text, ok := r.Content[0].(*mcp.TextContent)
	var value any
	var result mcpResult
	if r.IsError || !ok {
		h.t.Fatalf("invalid %s result", name)
	}
	// Match the Go SDK's exact numeric representation for structuredContent.
	decoder := json.NewDecoder(strings.NewReader(text.Text))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil || !reflect.DeepEqual(value, r.StructuredContent) ||
		json.Unmarshal([]byte(text.Text), &result) != nil {
		h.t.Fatalf("inconsistent %s content", name)
	}
	if name != "read" && name != "sent" && name != "group-read" && strings.Contains(text.Text, "synthetic ") {
		h.t.Fatalf("%s leaked message content", name)
	}
	return result
}

func (h mcpHost) list(name string, count int) []mcpResult {
	h.t.Helper()
	items := h.call(name, nil).Items
	if items == nil || len(items) != count {
		h.t.Fatalf("unexpected %s count, want %d", name, count)
	}
	return items
}

// Neither API returns the pending message ID. Test denial even if it is known.
func heldMCPNote(t *testing.T, ctx context.Context, dir, thread string) mcpArgs {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "registry.db"))
	if err != nil {
		t.Fatal("open held note fixture")
	}
	defer db.Close()
	var id string
	if db.QueryRowContext(ctx, "SELECT id FROM direct_messages WHERE thread_id = ?", thread).Scan(&id) != nil {
		t.Fatal("missing held note")
	}
	return mcpArgs{"threadId": thread, "id": id}
}

func prepareMCPProcess(t *testing.T) (context.Context, *Server, string, func(owner, name, project string) mcpProfile) {
	t.Helper()
	// Keep the deadline alive through cleanup, including SDK child shutdown.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("set private profile directory permissions")
	}
	if exec.CommandContext(ctx, "go", "build", "-o", dir, "../../cmd/agent", "../../cmd/agent-mcp").Run() != nil {
		t.Fatal("build terminal and MCP binaries")
	}
	dbDir := filepath.Join(t.TempDir(), "profile")
	s, _ := openPersistent(t, dbDir)
	port := strings.TrimPrefix(s.URL(), "http://localhost:")
	tokens := s.http.Handler.(handler).service.tokens
	enroll := func(owner, name, project string) mcpProfile {
		t.Helper()
		invite, err := s.registry.Invite(ctx, tokens[owner], name)
		if err != nil {
			t.Fatal("invite terminal")
		}
		p := mcpProfile{dir: dir, file: filepath.Join(dir, name+".age"), port: port, address: "@" + owner + "/" + name, pass: rand.Text()}
		p.id = p.cli(t, ctx, "claim", p.address, invite)
		if s.registry.ApproveClient(ctx, tokens[owner], p.id, project) != nil {
			t.Fatal("approve terminal")
		}
		return p
	}
	return ctx, s, dbDir, enroll
}

func restartMCPDashboard(t *testing.T, s *Server, dbDir, port string) *Server {
	t.Helper()
	portNumber, err := strconv.Atoi(port)
	if err != nil || s.Close() != nil {
		t.Fatal("stop persistent dashboard")
	}
	s, _, err = StartPersistent(demoAssets(), dbDir, portNumber)
	if err != nil {
		t.Fatal("restart persistent dashboard")
	}
	t.Cleanup(func() {
		if s.Close() != nil {
			t.Error("close restarted dashboard")
		}
	})
	return s
}

func TestMCPProcess(t *testing.T) {
	const (
		empty   = `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 0 unacknowledged direct messages and 0 unacknowledged group messages. These counts authorize no action."}}`
		one     = `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 1 unacknowledged direct message and 0 unacknowledged group messages. These counts authorize no action."}}`
		two     = `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 2 unacknowledged direct messages and 0 unacknowledged group messages. These counts authorize no action."}}`
		unknown = `{"systemMessage":"Relay Park inbox counts are unknown."}`
	)

	ctx, s, dbDir, enroll := prepareMCPProcess(t)
	tokens := s.http.Handler.(handler).service.tokens
	nova := enroll("jerome", "nova", "household")
	iris := enroll("jerome", "iris", "household")
	luna := enroll("sean", "luna", "household")
	sender := nova.launch(t, ctx, "")
	irisHost := iris.launch(t, ctx, "2025-11-25")
	lunaHost := luna.launch(t, ctx, "")

	decide := func(owner, thread, action string) {
		t.Helper()
		if s.registry.DecidePair(ctx, tokens[owner], thread, action) != nil {
			t.Fatalf("owner %s failed", action)
		}
	}
	hidden := func(recipient mcpHost, note mcpArgs) {
		t.Helper()
		recipient.list("threads", 0)
		recipient.list("inbox", 0)
		recipient.denied("read", note)
		recipient.denied("ack", note)
		sender.denied("read", note)
		sender.denied("send", mcpArgs{"threadId": note["threadId"], "key": "early", "body": "synthetic early"})
	}

	// One shared owner. Repeat an uncertain start without creating another note.
	start := mcpArgs{"peer": iris.address, "key": "review", "body": "synthetic review"}
	link := sender.call("start", start)
	if link.State != "pending" || link.Peer != iris.address || link.ThreadID == "" || !reflect.DeepEqual(sender.call("start", start), link) ||
		!reflect.DeepEqual(sender.list("threads", 1)[0], link) {
		t.Fatal("pending start or retry mismatch")
	}
	first := heldMCPNote(t, ctx, dbDir, link.ThreadID)
	hidden(irisHost, first)
	iris.checkInbox(t, ctx, "startup", empty)
	irisHost.close()
	decide("jerome", link.ThreadID, "allow")
	iris.checkInbox(t, ctx, "startup", one)
	iris.checkInbox(t, ctx, "resume", one)
	irisHost = iris.launch(t, ctx, "2025-11-25")
	if irisHost.list("threads", 1)[0].State != "active" || irisHost.list("inbox", 1)[0].ID != first["id"] || irisHost.call("read", first).Body != start["body"] {
		t.Fatal("offline note delivery failed")
	}
	iris.checkInbox(t, ctx, "resume", one)
	lunaHost.denied("read", first)
	lunaHost.denied("ack", first)
	reply := mcpArgs{"threadId": link.ThreadID, "key": "answer", "type": "notification", "body": "synthetic answer", "replyTo": first["id"]}
	lunaHost.denied("send", reply)
	sent := irisHost.call("send", reply)
	if sent.ID == "" || irisHost.call("send", reply).ID != sent.ID || irisHost.list("inbox", 1)[0].ID != first["id"] {
		t.Fatal("reply retry or implicit acknowledgement")
	}
	if irisHost.call("ack", first).ID != first["id"] {
		t.Fatal("wrong acknowledgement")
	}
	irisHost.list("inbox", 0)
	iris.checkInbox(t, ctx, "resume", empty)
	answer := mcpArgs{"threadId": link.ThreadID, "id": sent.ID}
	if item := sender.list("inbox", 1)[0]; item.ID != sent.ID || item.Type != "notification" || item.ReplyTo != first["id"] || item.From != iris.address || sender.call("read", answer).Body != reply["body"] {
		t.Fatal("linked reply missing")
	}

	// Keep the adapters open across a same-port dashboard restart. A read
	// reply remains queued, while acknowledged work stays cleared.
	s = restartMCPDashboard(t, s, dbDir, nova.port)
	tokens = s.http.Handler.(handler).service.tokens
	irisHost.list("inbox", 0)
	if sender.list("inbox", 1)[0].ID != sent.ID || irisHost.call("send", reply).ID != sent.ID {
		t.Fatal("pending reply or retry changed after restart")
	}

	// Across owners, even the second owner must wait for release.
	cross := sender.call("start", mcpArgs{"peer": luna.address, "key": "second", "body": "synthetic second"})
	second := heldMCPNote(t, ctx, dbDir, cross.ThreadID)
	hidden(lunaHost, second)
	view, err := s.registry.Conversation(ctx, tokens["sean"], luna.id, nova.id)
	if err != nil || view.State != "idle" || view.Note != "" || view.ID != "" {
		t.Fatal("proposal visible before release")
	}
	decide("jerome", cross.ThreadID, "allow")
	hidden(lunaHost, second)
	view, err = s.registry.Conversation(ctx, tokens["sean"], luna.id, nova.id)
	if err != nil || view.State != "incoming" || view.Note != "synthetic second" || view.ID != cross.ThreadID {
		t.Fatal("released proposal unavailable to owner")
	}
	luna.checkInbox(t, ctx, "resume", empty)
	decide("sean", cross.ThreadID, "accept")
	if lunaHost.list("inbox", 1)[0].ID != second["id"] || lunaHost.call("read", second).Body != "synthetic second" {
		t.Fatal("accepted proposal missing")
	}
	irisHost.denied("read", second)

	// Replacing keys on disk cannot refresh an already-running process.
	install := func(scope string) {
		t.Helper()
		key, err := s.registry.Rotate(ctx, tokens["jerome"], nova.id, scope)
		if err != nil || nova.cli(t, ctx, "install", scope, key) != nova.id {
			t.Fatal("replace key while adapter is running")
		}
	}
	if s.registry.Revoke(ctx, tokens["jerome"], nova.id, "read") != nil {
		t.Fatal("revoke read")
	}
	nova.checkInbox(t, ctx, "startup", unknown)
	sender.denied("read", answer)
	sender.call("identity", mcpArgs{"scope": "send"})
	install("read")
	nova.checkInbox(t, ctx, "startup", one)
	sender.denied("ack", answer)
	install("send")
	follow := mcpArgs{"threadId": cross.ThreadID, "key": "follow", "body": "synthetic follow"}
	sender.denied("send", follow)
	sender.close()
	sender = nova.launch(t, ctx, "")
	if sender.call("read", answer).Body != reply["body"] {
		t.Fatal("replacement read grant failed")
	}
	sender.call("ack", answer)
	sender.list("inbox", 0)
	followID := sender.call("send", follow).ID
	// The hook must still count both entries with only the read grant.
	for _, scope := range []string{"send", "listen"} {
		if s.registry.Revoke(ctx, tokens["sean"], luna.id, scope) != nil {
			t.Fatalf("revoke %s", scope)
		}
	}
	lunaHost.denied("identity", mcpArgs{"scope": "send"})
	luna.checkInbox(t, ctx, "startup", two)
	lunaHost.call("ack", second)
	luna.checkInbox(t, ctx, "resume", one)
	if item := lunaHost.list("inbox", 1)[0]; item.ID != followID || followID == "" {
		t.Fatal("replacement send or selective acknowledgement failed")
	}
	decide("sean", cross.ThreadID, "disconnect")
	luna.checkInbox(t, ctx, "startup", empty)
	lunaHost.list("inbox", 0)
	lunaHost.list("threads", 0)
	lunaHost.denied("read", mcpArgs{"threadId": cross.ThreadID, "id": followID})
	sender.denied("send", follow)
	sender.denied("send", mcpArgs{"threadId": cross.ThreadID, "key": "after-disconnect", "body": "synthetic new message"})
	if sender.list("threads", 1)[0].ThreadID != link.ThreadID || sender.call("read", answer).Body != reply["body"] {
		t.Fatal("disconnect affected unrelated link")
	}
}

func TestMCPProcessProjectAccess(t *testing.T) {
	ctx, s, _, enroll := prepareMCPProcess(t)
	jerome := s.http.Handler.(handler).service.tokens["jerome"]
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	robin := enroll("jerome", "robin", "household")
	sender := nova.launch(t, ctx, "")
	home := robin.launch(t, ctx, "")

	// Iris is offline when Jerome approves the review.
	start := mcpArgs{"peer": iris.address, "key": "review-01", "body": "synthetic code review request"}
	link := sender.call("start", start)
	if link.State != "pending" || s.registry.DecidePair(ctx, jerome, link.ThreadID, "allow") != nil {
		t.Fatal("approve Kite review")
	}
	reviewer := iris.launch(t, ctx, "")
	item := reviewer.list("inbox", 1)[0]
	note := mcpArgs{"threadId": link.ThreadID, "id": item.ID}
	if item.From != nova.address || reviewer.call("read", note).Body != start["body"] {
		t.Fatal("review request missing")
	}
	reply := mcpArgs{"threadId": link.ThreadID, "replyTo": item.ID, "key": "answer-01", "body": "synthetic review result"}
	sent := reviewer.call("send", reply)
	answer := mcpArgs{"threadId": link.ThreadID, "id": sent.ID}
	if result := sender.list("inbox", 1)[0]; result.ID != sent.ID || result.ReplyTo != item.ID || sender.call("read", answer).Body != reply["body"] {
		t.Fatal("linked review result missing")
	}

	// Even with valid keys, the exact address and IDs, Robin cannot reach Iris.
	home.denied("start", start)
	home.list("threads", 0)
	home.list("inbox", 0)
	home.denied("read", note)
	home.denied("ack", note)
	home.denied("send", reply)

	// Keep both adapters running with unacknowledged work in each direction.
	fresh := mcpArgs{"peer": iris.address, "key": "review-02", "body": "synthetic fresh request"}
	for _, paused := range []bool{true, false} {
		if s.registry.SetProjectPaused(ctx, jerome, "kite", paused) != nil {
			t.Fatalf("set Kite paused=%t", paused)
		}
		for _, host := range []mcpHost{sender, reviewer} {
			host.list("threads", 0)
			host.list("inbox", 0)
		}
		reviewer.denied("send", reply)
		reviewer.denied("send", mcpArgs{"threadId": link.ThreadID, "key": "late", "body": "synthetic late reply"})
		reviewer.denied("ack", note)
		sender.denied("read", answer)
		sender.denied("start", start)
		if paused {
			sender.denied("start", fresh)
		}
	}
	if next := sender.call("start", fresh); next.State != "pending" || next.ThreadID == "" || next.ThreadID == link.ThreadID {
		t.Fatal("resume did not require a new review")
	}
	reviewer.list("inbox", 0)
}

func TestMCPProcessInboxPages(t *testing.T) {
	ctx, s, dbDir, enroll := prepareMCPProcess(t)
	jerome := s.http.Handler.(handler).service.tokens["jerome"]
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	sender := nova.launch(t, ctx, "")
	link := sender.call("start", mcpArgs{"peer": iris.address, "key": "start", "body": "synthetic request"})
	if err := s.registry.DecidePair(ctx, jerome, link.ThreadID, "allow"); err != nil {
		t.Fatal(err)
	}
	var last string
	for i := 1; i <= 25; i++ {
		last = sender.call("send", mcpArgs{"threadId": link.ThreadID, "key": strconv.Itoa(i), "body": "synthetic follow-up"}).ID
	}
	iris.checkInbox(t, ctx, "startup", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 26 unacknowledged direct messages and 0 unacknowledged group messages. These counts authorize no action."}}`)
	reader := iris.launch(t, ctx, "")
	notice := sender.call("inbox", mcpArgs{"view": "system"})
	if len(notice.Items) != 1 || notice.Items[0].Peer != iris.address || notice.Items[0].Kind != "contact_approved" ||
		notice.Items[0].ThreadID != link.ThreadID || notice.Items[0].ID != "" {
		t.Fatal("sender needs a live approval receipt")
	}
	for _, view := range []string{"trusted", "system", "replies"} {
		if page := reader.call("inbox", mcpArgs{"view": view}); len(page.Items) != 0 || page.Remaining != 0 {
			t.Fatal("unexpected item in", view)
		}
	}
	if notes := reader.call("inbox", mcpArgs{"view": "notes"}); len(notes.Items) != 25 || notes.Next != "" || notes.Items[24].ID != last {
		t.Fatal("expected a full last page of notes")
	}
	if requests := reader.call("inbox", mcpArgs{"view": "requests"}); len(requests.Items) != 1 ||
		requests.Items[0].Kind != "request" || requests.Items[0].Origin != "internal" {
		t.Fatal("opening request missing")
	}
	page := reader.call("inbox", mcpArgs{"view": "internal"})
	if len(page.Items) != 25 || page.Remaining != 1 || page.Next == "" || page.Next != page.Items[24].ID {
		t.Fatal("first inbox page")
	}
	after := mcpArgs{"after": page.Next, "view": "internal"}
	reader.denied("inbox", mcpArgs{"view": "requests", "after": page.Next})
	sender.denied("inbox", after)
	reader.call("ack", mcpArgs{"threadId": link.ThreadID, "id": page.Next})
	tail := reader.call("inbox", after)
	if len(tail.Items) != 1 || tail.Items[0].ID != last || tail.Next != "" || tail.Remaining != 0 {
		t.Fatal("continuation after acknowledgement")
	}
	// Continue from the same position with the encrypted CLI profile.
	cmd := exec.CommandContext(ctx, filepath.Join(iris.dir, "agent"), "-profile", iris.file, "-port", iris.port, "inbox", "internal", page.Next)
	cmd.Stdin = strings.NewReader(iris.pass + "\n")
	data, err := cmd.Output()
	var cli mcpResult
	if err != nil || json.Unmarshal(data, &cli) != nil || !reflect.DeepEqual(tail, cli) {
		t.Fatal("CLI and MCP continued to different pages")
	}
	// The same 26 messages have a different order and a separate cursor
	// in history. Acknowledging the anchor must not hide it after restart.
	history := sender.call("history", mcpArgs{"threadId": link.ThreadID})
	if len(history.Items) != 25 || history.Items[0].ID != last || history.Items[0].From != nova.address || history.Items[0].To != iris.address || history.Next != page.Items[1].ID || history.Remaining != 1 {
		t.Fatal("expected newest history page")
	}
	target := mcpArgs{"threadId": link.ThreadID, "id": history.Next}
	reader.call("ack", target)
	s = restartMCPDashboard(t, s, dbDir, nova.port)
	jerome = s.http.Handler.(handler).service.tokens["jerome"]
	older := reader.call("history", mcpArgs{"threadId": link.ThreadID, "before": history.Next})
	if len(older.Items) != 1 || older.Items[0].Kind != "request" || older.Next != "" || older.Remaining != 0 {
		t.Fatal("lost history after restart")
	}
	var cliHistory, cliSent mcpResult
	if json.Unmarshal(iris.transfer(t, ctx, "", "history", link.ThreadID, history.Next), &cliHistory) != nil || !reflect.DeepEqual(older, cliHistory) {
		t.Fatal("history continuation differs between adapters")
	}
	sent := sender.call("sent", target)
	if sent.Body != "synthetic follow-up" || sent.ID != history.Next || json.Unmarshal(nova.transfer(t, ctx, "", "sent", link.ThreadID, history.Next), &cliSent) != nil || !reflect.DeepEqual(sent, cliSent) {
		t.Fatal("sent message differs between adapters")
	}
	sender.denied("ack", target)
	sender.denied("read", target)
	reader.denied("sent", target)
	nova.transfer(t, ctx, "denied", "ack", link.ThreadID, history.Next)
	nova.transfer(t, ctx, "denied", "read", link.ThreadID, history.Next)
	iris.transfer(t, ctx, "denied", "sent", link.ThreadID, history.Next)
	reader.list("inbox", 24)
	if err := s.registry.SetProjectPaused(ctx, jerome, "kite", true); err != nil {
		t.Fatal(err)
	}
	reader.denied("history", mcpArgs{"threadId": link.ThreadID, "before": history.Next})
	sender.denied("sent", target)
	reader.denied("inbox", after)
	sender.denied("inbox", mcpArgs{"view": "system", "after": link.ThreadID})
	reader.list("inbox", 0)
}

// Run the CLI with encrypted profiles and a real dashboard. Keep both the
// unlock input and command results off the terminal, even on failure.
func (p mcpProfile) transfer(t *testing.T, ctx context.Context, wantError string, args ...string) []byte {
	t.Helper()
	flags := []string{"-profile", p.file, "-port", p.port}
	cmd := exec.CommandContext(ctx, filepath.Join(p.dir, "agent"), append(flags, args...)...)
	cmd.Stdin = strings.NewReader(p.pass + "\n")
	out, err := cmd.Output()
	if (err == nil) != (wantError == "") || ctx.Err() != nil || wantError != "" && strings.TrimSpace(string(out)) != `{"error":"`+wantError+`"}` {
		t.Fatalf("unexpected terminal %s result", args[0])
	}
	return out
}

func TestMCPProcessPrivateShares(t *testing.T) {
	ctx, s, dbDir, enroll := prepareMCPProcess(t)
	jerome := s.http.Handler.(handler).service.tokens["jerome"]
	a := enroll("jerome", "nova", "kite")
	b := enroll("jerome", "iris", "kite")
	sender := a.launch(t, ctx, "")
	thread := sender.call("start", mcpArgs{"peer": b.address, "key": "start", "body": "synthetic request"}).ThreadID
	if s.registry.DecidePair(ctx, jerome, thread, "allow") != nil {
		t.Fatal("approve pair")
	}

	// Publish a folder while the recipient is offline. A later local edit
	// must not change the bytes the other terminal receives.
	dir := t.TempDir()
	source := filepath.Join(dir, "fixtures")
	bin := filepath.Join(source, "sub", "raw.bin")
	raw := []byte{0, 255, 1}
	if os.MkdirAll(filepath.Dir(bin), 0700) != nil || os.WriteFile(bin, raw, 0700) != nil ||
		os.WriteFile(filepath.Join(source, "empty"), nil, 0600) != nil {
		t.Fatal("create fixtures")
	}
	var posted struct{ ID string }
	if json.Unmarshal(a.transfer(t, ctx, "", "share", thread, "drop", source), &posted) != nil || posted.ID == "" {
		t.Fatal("expected a message ID")
	}
	if os.WriteFile(bin, []byte("edited"), 0600) != nil {
		t.Fatal("edit original")
	}
	a.transfer(t, ctx, "denied", "share", thread, "drop", source)

	s = restartMCPDashboard(t, s, dbDir, a.port)
	jerome = s.http.Handler.(handler).service.tokens["jerome"]
	reader := b.launch(t, ctx, "2025-11-25")
	if note := reader.list("inbox", 2)[1]; note.ID != posted.ID || note.Attachment != "folder" || note.Name != "" || note.Files != nil {
		t.Fatal("expected generic folder note")
	}
	list := mcpArgs{"threadId": thread}
	items := reader.call("shares", list).Items
	if len(items) != 1 || items[0].ID != posted.ID || items[0].Name != "fixtures" || len(items[0].Files) != 2 || items[0].Files[1].Size != len(raw) {
		t.Fatal("expected one manifest")
	}
	target := mcpArgs{"threadId": thread, "id": posted.ID}
	reader.call("ack", target)
	get := mcpArgs{"threadId": thread, "id": posted.ID, "path": "sub/raw.bin"}
	if file := reader.call("fetch", get); file.Data != "AP8B" || file.Path != get["path"] || file.SHA256 != items[0].Files[1].SHA256 {
		t.Fatal("exact binary fetch")
	}

	dest := filepath.Join(dir, "copy")
	var saved struct{ Files, Bytes int }
	if json.Unmarshal(b.transfer(t, ctx, "", "fetch", thread, posted.ID, dest), &saved) != nil || saved.Files != 2 || saved.Bytes != len(raw) {
		t.Fatal("save folder")
	}
	b.transfer(t, ctx, "unavailable", "fetch", thread, posted.ID, dest)
	reader.denied("unshare", target)
	sender.call("unshare", target)
	reader.denied("fetch", get)
	if len(reader.call("shares", list).Items) != 0 || reader.call("read", target).Attachment != "removed" {
		t.Fatal("live marker after withdrawal")
	}
	for path, want := range map[string][]byte{"sub/raw.bin": raw, "empty": nil} {
		filename := filepath.Join(dest, path)
		info, statErr := os.Stat(filename)
		data, err := os.ReadFile(filename)
		if err != nil || statErr != nil || info.Mode().Perm() != 0600 || !bytes.Equal(data, want) {
			t.Fatal("private copy did not survive withdrawal intact")
		}
	}

	// Reverse direction with explicit inline text and pause the project
	// while both adapters are still attached.
	const text = "review <example> 한글"
	upload := map[string]any{"threadId": thread, "key": "result", "kind": "file", "name": "review.md",
		"files": []mcpArgs{{"path": "review.md", "text": text}}}
	id := reader.call("share", upload).ID
	get = mcpArgs{"threadId": thread, "id": id, "path": "review.md"}
	if sender.call("fetch", get).Text != text {
		t.Fatal("inline text was altered")
	}
	if err := s.registry.Revoke(ctx, jerome, a.id, "read"); err != nil {
		t.Fatal("revoke read")
	}
	sender.denied("fetch", get)
	sender.denied("shares", list)
	if reader.call("fetch", get).Text != text {
		t.Fatal("a read revocation affected the other participant")
	}
	if err := s.registry.SetProjectPaused(ctx, jerome, "kite", true); err != nil {
		t.Fatal("pause")
	}
	reader.denied("fetch", get)
	reader.denied("share", upload)
}

func TestMCPProcessGroups(t *testing.T) {
	ctx, s, dir, enroll := prepareMCPProcess(t)
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	fern := enroll("jerome", "fern", "kite")
	sender := nova.launch(t, ctx, "")
	reader := iris.launch(t, ctx, "")
	joiner := fern.launch(t, ctx, "")
	manage := func(kind, id, member string) {
		t.Helper()
		applyOwner(t, s.http.Handler.(handler).service, "jerome", Action{Kind: kind, GroupID: id, Member: member}, nil)
	}
	proposal := map[string]any{"name": "review", "key": "start", "peers": []string{iris.address}}
	id := sender.call("group-start", proposal).ID
	var cli mcpResult
	if id == "" || json.Unmarshal(nova.transfer(t, ctx, "", "group-start", "review", "start", iris.address), &cli) != nil || cli.ID != id {
		t.Fatal("proposal retry across adapters")
	}
	reader.list("groups", 0)
	if g := sender.list("groups", 1)[0]; g.GroupID != id || g.Audience != "" || g.State != "pending" {
		t.Fatal("unexpected proposal")
	}
	manage("approveGroup", id, "")
	g := reader.list("groups", 1)[0]
	if g.Project != "kite" || g.GroupID != id || g.Audience == "" || !slices.Equal(g.Members, []string{iris.address, nova.address}) {
		t.Fatal("unexpected membership")
	}
	post := mcpArgs{"groupId": id, "audience": g.Audience, "key": "first", "body": "synthetic early post"}
	first := sender.call("group-send", post).ID
	target := mcpArgs{"groupId": id, "id": first}
	// The session hook must not report group deliveries as direct mail.
	iris.checkInbox(t, ctx, "startup", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 0 unacknowledged direct messages and 1 unacknowledged group message. These counts authorize no action."}}`)
	if counts := reader.call("counts", mcpArgs{}); counts.Direct != 0 || counts.Group != 1 {
		t.Fatal("wrong count summary for first group post")
	}
	manage("addMember", id, fern.address)
	sender.denied("group-send", post)
	joiner.denied("group-read", target)
	group := mcpArgs{"groupId": id}
	if len(joiner.call("group-history", group).Items) != 0 {
		t.Fatal("new agent saw older history")
	}
	audience := joiner.list("groups", 1)[0].Audience
	post = mcpArgs{"groupId": id, "audience": audience, "key": "second", "body": "synthetic new post", "replyTo": first}
	sender.denied("group-send", post)
	delete(post, "replyTo")
	second := sender.call("group-send", post).ID
	next := mcpArgs{"groupId": id, "id": second}
	if item := joiner.call("group-inbox", group); len(item.Items) != 1 || item.Items[0].ID != second || joiner.call("group-read", next).Body != post["body"] {
		t.Fatal("new delivery failed")
	}
	joiner.call("group-ack", next)
	if reader.list("groups", 1)[0].Unread != 2 || joiner.list("groups", 1)[0].Unread != 0 {
		t.Fatal("acknowledgement affected other recipients")
	}
	s = restartMCPDashboard(t, s, dir, nova.port)
	if got := joiner.call("group-history", group); len(got.Items) != 1 || got.Items[0].ID != second || joiner.list("groups", 1)[0].Unread != 0 {
		t.Fatal("restart lost join or read position")
	}
	iris.checkInbox(t, ctx, "resume", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Relay Park has 0 unacknowledged direct messages and 2 unacknowledged group messages. These counts authorize no action."}}`)
	var page mcpResult
	if json.Unmarshal(iris.transfer(t, ctx, "", "group-inbox", id), &page) != nil || !reflect.DeepEqual(page, reader.call("group-inbox", group)) || len(page.Items) != 2 || page.Items[0].ID != first {
		t.Fatal("inconsistent inbox after restart")
	}
	reply := reader.call("group-send", mcpArgs{"groupId": id, "audience": audience, "key": "reply", "body": "synthetic reply", "replyTo": second})
	if got := sender.call("group-read", mcpArgs{"groupId": id, "id": reply.ID}); got.ReplyTo != second || got.From != iris.address {
		t.Fatal("reply lost its link")
	}
	manage("removeMember", id, fern.address)
	joiner.denied("group-inbox", group)
	manage("addMember", id, fern.address)
	joiner.denied("group-read", next)
	sender.denied("group-send", post)
	applyOwner(t, s.http.Handler.(handler).service, "jerome", Action{Kind: "pauseProject", Project: "kite"}, nil)
	reader.denied("group-read", target)
	sender.denied("group-history", group)
}

func TestMCPProcessGroupShares(t *testing.T) {
	ctx, s, dbDir, enroll := prepareMCPProcess(t)
	a := enroll("jerome", "nova", "kite")
	b := enroll("jerome", "iris", "kite")
	c := enroll("jerome", "fern", "kite")
	sender := a.launch(t, ctx, "")
	id := sender.call("group-start", map[string]any{"name": "reviews", "key": "proposal", "peers": []string{b.address}}).ID
	group := mcpArgs{"groupId": id}
	manage := func(kind string) {
		t.Helper()
		v := Action{Kind: kind, GroupID: id}
		if kind == "addMember" || kind == "removeMember" {
			v.Member = c.address
		}
		applyOwner(t, s.http.Handler.(handler).service, "jerome", v, nil)
	}
	manage("approveGroup")
	audience := sender.list("groups", 1)[0].Audience

	// One immutable binary folder, sent while both peers are offline. Only
	// the original recipient can retrieve it when a third member joins.
	dir := t.TempDir()
	source := filepath.Join(dir, "bundle")
	path := filepath.Join(source, "images", "pixel.bin")
	raw := []byte{0, 255, 1}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, raw, 0600) != nil || os.WriteFile(filepath.Join(source, "empty"), nil, 0600) != nil {
		t.Fatal("prepare fixture")
	}
	var receipt mcpResult
	args := []string{"group-share", id, audience, "upload", source}
	if json.Unmarshal(a.transfer(t, ctx, "", args...), &receipt) != nil || receipt.ID == "" {
		t.Fatal("no upload receipt")
	}
	if os.WriteFile(path, []byte("changed"), 0600) != nil {
		t.Fatal("edit fixture")
	}
	a.transfer(t, ctx, "denied", args...)
	manage("addMember")
	s = restartMCPDashboard(t, s, dbDir, a.port)
	reader := b.launch(t, ctx, "")
	joined := c.launch(t, ctx, "")
	target := mcpArgs{"groupId": id, "id": receipt.ID}
	get := mcpArgs{"groupId": id, "id": receipt.ID, "path": "images/pixel.bin"}
	if page := reader.call("group-inbox", group); len(page.Items) != 1 || page.Items[0].Attachment != "folder" || page.Items[0].ID != receipt.ID || page.Items[0].Files != nil || page.Items[0].Name != "" {
		t.Fatal("expected generic group delivery")
	}
	if len(joined.call("group-shares", group).Items) != 0 {
		t.Fatal("late join saw private names")
	}
	joined.denied("group-fetch", get)
	c.transfer(t, ctx, "denied", "group-fetch", id, receipt.ID, filepath.Join(dir, "hidden"))
	reader.denied("group-unshare", target)
	reader.call("group-ack", target)
	files := reader.call("group-shares", group).Items
	if len(files) != 1 || files[0].GroupID != id || files[0].Name != "bundle" || len(files[0].Files) != 2 {
		t.Fatal("metadata missing after restart")
	}
	if file := reader.call("group-fetch", get); file.Data != "AP8B" || file.SHA256 != files[0].Files[1].SHA256 {
		t.Fatal("unexpected binary result")
	}
	dest := filepath.Join(dir, "copy")
	b.transfer(t, ctx, "", "group-fetch", id, receipt.ID, dest)
	b.transfer(t, ctx, "unavailable", "group-fetch", id, receipt.ID, dest)
	sender.call("group-unshare", target)
	reader.denied("group-fetch", get)
	if reader.call("group-read", target).Attachment != "removed" || len(reader.call("group-shares", group).Items) != 0 {
		t.Fatal("withdrawal not reflected")
	}
	for path, want := range map[string][]byte{"empty": {}, "images/pixel.bin": raw} {
		saved := filepath.Join(dest, path)
		info, err := os.Stat(saved)
		data, readErr := os.ReadFile(saved)
		if err != nil || readErr != nil || info.Mode().Perm() != 0600 || !bytes.Equal(data, want) {
			t.Fatal("private copy changed")
		}
	}

	// Going the other way, send inline text to the verified three-agent
	// roster and fetch just one path through the CLI.
	const text = "Ready for review. 한글"
	upload := map[string]any{"groupId": id, "audience": audience, "key": "reply", "kind": "file", "name": "response.txt", "files": []mcpArgs{{"path": "response.txt", "text": text}}}
	reader.denied("group-share", upload)
	upload["audience"] = reader.list("groups", 1)[0].Audience
	reply := reader.call("group-share", upload).ID
	if retry := reader.call("group-share", upload); retry.ID != reply {
		t.Fatal("changed receipt on retry")
	}
	get = mcpArgs{"groupId": id, "id": reply, "path": "response.txt"}
	if joined.call("group-fetch", get).Text != text {
		t.Fatal("inline text changed")
	}
	dest = filepath.Join(dir, "response")
	c.transfer(t, ctx, "", "group-fetch", id, reply, dest, "response.txt")
	if data, err := os.ReadFile(dest); err != nil || string(data) != text {
		t.Fatal("selected download failed")
	}
	manage("removeMember")
	joined.denied("group-fetch", get)
	manage("addMember")
	joined.denied("group-fetch", get)
	if sender.call("group-fetch", get).Text != text {
		t.Fatal("unrelated removal changed access")
	}
	b.transfer(t, ctx, "", "group-unshare", id, reply)
	sender.denied("group-fetch", get)
}
