//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"agent-messenger/internal/clientid"
	"agent-messenger/internal/sharing"
)

// Every action starts the actual command afresh. Keep all private inputs and
// outputs out of test diagnostics, even when an assertion fails.
func TestAgentProcess(t *testing.T) {
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("private fixture")
	}
	file := filepath.Join(dir, "nova.age")
	binary := filepath.Join(dir, "agent")
	if exec.Command("go", "build", "-o", binary, ".").Run() != nil {
		t.Fatal("cannot build terminal command")
	}
	const address = "@alex/nova"
	const pass = "private fixture unlock\n"
	const thread = "-AAAAAAAAAAAAAAAAAAAAA"
	const message = "--AAAAAAAAAAAAAAAAAAAA"
	const sent = "BBBBBBBBBBBBBBBBBBBBBA"
	const digestABC = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	const shared = `"threadId":"` + thread + `","id":"` + sent + `"`
	const groupShared = `"groupId":"` + thread + `","id":"` + sent + `"`
	const peer = "@alex/muse"
	const audience = "CCCCCCCCCCCCCCCCCCCCCA"
	const groupEntry = `"groupId":"` + thread + `","id":"` + message + `","from":"` + peer + `","at":"2026-12-13T00:00:00Z","replyTo":""`
	const metadata = `"threadId":"` + thread + `","id":"` + message + `","from":"` + peer + `","at":"2026-12-13T00:00:00Z","replyTo":"","origin":"internal","kind":"note","type":"message"`
	const earlier = `"threadId":"` + thread + `","id":"` + sent + `","from":"` + address + `","to":"` + peer + `","at":"2026-12-12T23:59:00Z","replyTo":"","kind":"request","type":"message"`
	page := make([]string, 25)
	for i := range page {
		page[i] = "{" + strings.Replace(metadata, message, fmt.Sprintf("%021dA", i), 1) + "}"
	}
	page[24] = "{" + metadata + "}"
	const text = "  fixture reply  "
	const deadline = "2026-12-14T12:00:00Z"
	const slot = "2026-12-14T14:00:00Z"
	token := func(b byte) string { return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }
	invitation, replacement, foreign := token(1), token(2), token(3)
	var requests, sends atomic.Int32
	var active, rotated, mismatched, substitute atomic.Bool
	var id string
	var staged []byte
	claimReply := "lost"
	var digests clientid.Digests
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		port := strings.TrimPrefix(r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr).String(), "127.0.0.1:")
		requests.Add(1)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		data, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Host != "localhost:"+port || r.Header.Get("X-Agent-Client") != "1" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unsafe request")
			return
		}
		var q map[string]string
		if r.URL.Path != "/api/client/share" && r.URL.Path != "/api/client/group-share" && r.URL.Path != "/api/client/group-start" && json.Unmarshal(data, &q) != nil {
			t.Error("bad request")
			return
		}
		auth := r.Header.Get("Authorization")
		if r.URL.Path == "/api/client/claim" {
			ciphertext, e := os.ReadFile(file)
			if e != nil || !bytes.HasPrefix(ciphertext, []byte("age-encryption.org/v1")) || bytes.Contains(ciphertext, []byte(address)) || auth != "" || q["address"] != address || q["invitation"] != invitation || len(q) != 5 {
				t.Error("claim was not staged securely")
				return
			}
			digests = clientid.Digests{Read: q["readDigest"], Send: q["sendDigest"], Listen: q["listenDigest"]}
			id, err = digests.ID()
			if err != nil {
				t.Error("invalid identity")
				return
			}
			staged = ciphertext
			responseID, responseAddress := id, address
			switch claimReply {
			case "lost":
				// Simulate a committed claim whose response was lost.
				panic(http.ErrAbortHandler)
			case "wrong-id":
				responseID = "cli_" + strings.Repeat("0", 64)
			case "wrong-address":
				responseAddress = "@sam/nova"
			}
			io.WriteString(w, `{"id":"`+responseID+`","address":"`+responseAddress+`"}`)
			return
		}
		key, ok := strings.CutPrefix(auth, "Bearer ")
		sum := sha256.Sum256([]byte(key))
		digest := base64.RawURLEncoding.EncodeToString(sum[:])
		scope := ""
		switch digest {
		case digests.Read:
			scope = "read"
		case digests.Send:
			scope = "send"
		case digests.Listen:
			scope = "listen"
		}
		if key == replacement || key == foreign {
			scope = "read"
		}
		if !ok || scope == "" {
			t.Error("unexpected credential")
			return
		}
		if !active.Load() || scope == "read" && rotated.Load() && key != replacement && key != foreign {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/client/identity":
			if len(q) != 1 || q["scope"] != scope {
				w.WriteHeader(403)
				return
			}
			responseID := id
			if key == foreign || mismatched.Load() {
				responseID = "cli_" + strings.Repeat("0", 64)
			}
			io.WriteString(w, `{"id":"`+responseID+`","address":"`+address+`"}`)
		case "/api/client/approval-request":
			if scope != "send" || len(q) != 5 || q["threadId"] != thread || q["key"] != "-propose" || q["venue"] != "willow" || q["slot"] != slot || q["deadline"] != deadline {
				t.Error("unexpected proposal")
			}
			io.WriteString(w, `{"id":"`+message+`"}`)
		case "/api/client/approval-execute":
			if scope != "send" || len(q) != 5 || q["threadId"] != thread || q["taskId"] != message || q["key"] != "-book" || q["venue"] != "willow" || q["slot"] != slot {
				t.Error("unexpected execution")
			}
			io.WriteString(w, `{"id":"`+sent+`"}`)
		case "/api/client/task-request":
			if scope != "send" || len(q) != 4 || q["threadId"] != thread || q["key"] != "-ask" || q["deadline"] != deadline || q["body"] != text {
				t.Error("unexpected task request")
			}
			io.WriteString(w, `{"id":"`+message+`"}`)
		case "/api/client/tasks":
			if scope != "read" || len(q) != 1 || q["threadId"] != thread {
				t.Error("unexpected task list")
			}
			io.WriteString(w, `{"enabled":true,"items":[{"id":"`+message+`","from":"`+peer+`","deadline":"`+deadline+`","state":"requested","latest":"`+message+`"}]}`)
		case "/api/client/task-inbox":
			if scope != "read" {
				t.Error("wrong task inbox grant")
			}
			switch string(data) {
			case "{}":
				io.WriteString(w, `{"items":[{"threadId":"`+thread+`","id":"`+message+`","from":"`+peer+`","nextActor":"`+address+`","nextAction":"decide","state":"requested","deadline":"`+deadline+`","latest":"`+message+`"}],"remaining":0}`)
			case `{"after":"` + message + `"}`:
				io.WriteString(w, `{"items":[],"remaining":0}`)
			case `{"after":"` + sent + `"}`:
				io.WriteString(w, `{"items":[],"remaining":0,"result":"`+text+`"}`)
			default:
				t.Error("unexpected task inbox query")
			}
		case "/api/client/task-update":
			if scope != "send" || q["threadId"] != thread || q["taskId"] != message {
				t.Error("wrong task target")
			}
			switch q["action"] {
			case "accept":
				if len(q) != 4 || q["key"] != "-take" {
					t.Error("unexpected acceptance arguments")
				}
			case "complete", "fail":
				if len(q) != 5 || q["key"] != "-"+q["action"] || q["result"] != text {
					t.Error("unexpected task result")
				}
			default:
				t.Error("unexpected task action")
			}
			io.WriteString(w, `{"id":"`+sent+`"}`)
		case "/api/client/group-start":
			var proposal struct {
				Name  string   `json:"name"`
				Key   string   `json:"key"`
				Peers []string `json:"peers"`
			}
			if scope != "send" || json.Unmarshal(data, &proposal, json.RejectUnknownMembers(true)) != nil || proposal.Name != "team" || proposal.Key != "-first" || strings.Join(proposal.Peers, ",") != "@alex/muse,@alex/agent" {
				t.Error("unexpected proposal")
			}
			io.WriteString(w, `{"id":"`+thread+`"}`)
		case "/api/client/groups":
			if scope != "read" || string(data) != "{}" {
				t.Error("unexpected group list request")
			}
			io.WriteString(w, `{"items":[{"groupId":"`+thread+`","name":"team","project":"lab","state":"active","members":["@alex/agent","@alex/muse","@alex/nova"],"unread":1,"audience":"`+audience+`"}]}`)
		case "/api/client/group-send":
			if scope != "send" || len(q) != 5 || q["groupId"] != thread || q["audience"] != audience || q["key"] != "-retry" || q["body"] != text || q["replyTo"] != message {
				t.Error("unexpected group send")
			}
			io.WriteString(w, `{"id":"`+sent+`"}`)
		case "/api/client/group-inbox", "/api/client/group-history":
			cursor := "after"
			if r.URL.Path == "/api/client/group-history" {
				cursor = "before"
			}
			if scope != "read" || len(q) != 2 || q["groupId"] != thread || q[cursor] != sent {
				t.Error("unexpected group page query")
			}
			io.WriteString(w, `{"items":[{`+groupEntry+`}],"remaining":0}`)
		case "/api/client/group-read", "/api/client/group-ack":
			if scope != "read" || len(q) != 2 || q["groupId"] != thread || q["id"] != message {
				t.Error("unexpected group message target")
			}
			if r.URL.Path == "/api/client/group-read" {
				io.WriteString(w, `{`+groupEntry+`,"body":"\u001b[0m\u202e"}`)
			} else {
				io.WriteString(w, `{"groupId":"`+thread+`","id":"`+message+`"}`)
			}
		case "/api/client/start":
			if scope != "send" || len(q) != 3 || q["peer"] != peer || q["key"] != "-first" || q["body"] != text {
				t.Error("invalid start request")
				return
			}
			target := peer
			if substitute.Load() {
				target = "@sam/muse"
			}
			io.WriteString(w, `{"threadId":"`+thread+`","peer":"`+target+`","state":"pending"}`)
		case "/api/client/threads":
			if scope != "read" || len(q) != 0 {
				t.Error("invalid thread query")
				return
			}
			state := "active"
			if substitute.Load() {
				state = "proposed"
			}
			io.WriteString(w, `{"items":[{"threadId":"`+thread+`","peer":"`+peer+`","state":"`+state+`"}]}`)
		case "/api/client/counts":
			if scope != "read" || string(data) != "{}" {
				t.Error("invalid summary request")
			}
			io.WriteString(w, `{"direct":26,"group":91}`)
		case "/api/client/inbox":
			if scope != "read" {
				t.Error("wrong inbox grant")
				return
			}
			switch {
			case string(data) == "{}":
				io.WriteString(w, `{"items":[`+strings.Join(page, ",")+`],"remaining":1,"next":"`+message+`"}`)
			case string(data) == `{"after":"`+message+`"}`:
				io.WriteString(w, `{"items":[{`+strings.Replace(metadata, message, sent, 1)+`}],"remaining":0}`)
			case string(data) == `{"after":"`+sent+`"}`:
				io.WriteString(w, `{"items":[],"remaining":0,"next":"`+invitation+`"}`)
			case string(data) == `{"view":"notes"}`:
				io.WriteString(w, `{"items":[{`+metadata+`}],"remaining":0}`)
			case len(q) == 2 && q["view"] == "system" && q["after"] == sent:
				io.WriteString(w, `{"items":[{"kind":"contact_approved","threadId":"`+thread+`","peer":"`+peer+`"}],"remaining":0}`)
			default:
				t.Error("bad inbox request")
			}
		case "/api/client/read":
			if scope != "read" || len(q) != 2 || q["threadId"] != thread || q["id"] != message {
				t.Error("bad read")
				return
			}
			io.WriteString(w, `{`+metadata+`,"body":"\u001b[0m\u009b\u007f\u202e"}`)
		case "/api/client/history":
			if scope != "read" || q["threadId"] != thread {
				t.Error("wrong history grant or thread")
				return
			}
			switch {
			case len(q) == 1:
				io.WriteString(w, `{"items":[{`+earlier+`}],"remaining":0}`)
			case len(q) == 2 && q["before"] == sent:
				io.WriteString(w, `{"items":[],"remaining":0}`)
			default:
				t.Error("wrong history cursor")
			}
		case "/api/client/sent":
			if scope != "read" || len(q) != 2 || q["threadId"] != thread || q["id"] != sent {
				t.Error("invalid sent request")
				return
			}
			io.WriteString(w, `{`+earlier+`,"body":"\u001b[0m\u009b\u007f\u202e"}`)
		case "/api/client/ack":
			if scope != "read" || len(q) != 2 || q["threadId"] != thread || q["id"] != message {
				t.Error("bad acknowledgement")
				return
			}
			io.WriteString(w, `{"id":"`+message+`","threadId":"`+thread+`"}`)
		case "/api/client/group-share":
			var upload sharing.GroupUpload
			if scope != "send" || json.Unmarshal(data, &upload, json.RejectUnknownMembers(true)) != nil ||
				upload.GroupID != thread || upload.Audience != audience || upload.Key != "-group" || upload.Kind != "file" || upload.Name != "patch.txt" ||
				len(upload.Files) != 1 || upload.Files[0].Path != "patch.txt" || string(upload.Files[0].Data) != "abc" {
				t.Error("unexpected group upload or local path disclosure")
			}
			io.WriteString(w, `{"id":"`+sent+`"}`)
		case "/api/client/group-shares":
			if scope != "read" || len(q) != 1 || q["groupId"] != thread {
				t.Error("invalid group manifest query")
			}
			io.WriteString(w, `{"items":[{`+groupShared+`,"from":"`+address+`","kind":"file","name":"patch.txt","files":[{"path":"patch.txt","size":3,"sha256":"`+digestABC+`"}]}]}`)
		case "/api/client/group-fetch":
			if scope != "read" || len(q) != 3 || q["groupId"] != thread || q["id"] != sent || q["path"] != "patch.txt" {
				t.Error("invalid group fetch or destination disclosure")
			}
			io.WriteString(w, `{`+groupShared+`,"path":"patch.txt","data":"YWJj","sha256":"`+digestABC+`"}`)
		case "/api/client/group-unshare":
			if scope != "send" || len(q) != 2 || q["groupId"] != thread || q["id"] != sent {
				t.Error("invalid group withdrawal")
			}
			io.WriteString(w, `{`+groupShared+`}`)
		case "/api/client/share":
			var upload sharing.Upload
			if scope != "send" || json.Unmarshal(data, &upload, json.RejectUnknownMembers(true)) != nil ||
				upload.ThreadID != thread || upload.Key != "-snapshot" || upload.Kind != "file" || upload.Name != "patch.txt" ||
				len(upload.Files) != 1 || upload.Files[0].Path != "patch.txt" || string(upload.Files[0].Data) != "abc" {
				t.Error("unexpected upload or local path disclosure")
				return
			}
			io.WriteString(w, `{"id":"`+sent+`"}`)
		case "/api/client/shares":
			if scope != "read" || len(q) != 1 || q["threadId"] != thread {
				t.Error("invalid manifest query")
				return
			}
			io.WriteString(w, `{"items":[{`+shared+`,"from":"`+address+`","kind":"file","name":"patch.txt","files":[{"path":"patch.txt","size":3,"sha256":"`+digestABC+`"}]}]}`)
		case "/api/client/fetch":
			if scope != "read" || len(q) != 3 || q["threadId"] != thread || q["id"] != sent || q["path"] != "patch.txt" {
				t.Error("invalid fetch or local destination disclosure")
				return
			}
			io.WriteString(w, `{`+shared+`,"path":"patch.txt","data":"YWJj","sha256":"`+digestABC+`"}`)
		case "/api/client/unshare":
			if scope != "send" || len(q) != 2 || q["threadId"] != thread || q["id"] != sent {
				t.Error("invalid withdrawal")
				return
			}
			io.WriteString(w, `{`+shared+`}`)
		case "/api/client/send":
			ordinary := len(q) == 4 && q["key"] == "-retry"
			typed := len(q) == 5 && q["key"] == "-ask" && q["type"] == "question"
			if scope != "send" || !(ordinary || typed) || q["threadId"] != thread || q["replyTo"] != message || q["body"] != text {
				t.Error("bad linked reply")
				return
			}
			sends.Add(1)
			io.WriteString(w, `{"id":"`+sent+`"}`)
		default:
			t.Error("unexpected route")
		}
	}))
	defer server.Close()
	port := strings.TrimPrefix(server.URL, "http://127.0.0.1:")
	run := func(success bool, stdin string, args ...string) map[string]any {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"-port", port, "-profile", file}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
		out, err := cmd.Output()
		var result map[string]any
		if success != (err == nil) || errOut.Len() != 0 || bytes.Count(out, []byte("\n")) != 1 || json.Unmarshal(out, &result) != nil || result == nil {
			t.Fatalf("unexpected %s outcome", args[0])
		}
		for _, v := range []string{strings.TrimSpace(pass), invitation, replacement, foreign, text, "\x1b", "\u009b", "\x7f", "\u202e", "http://"} {
			if bytes.Contains(out, []byte(v)) {
				t.Fatal("unsafe output")
			}
		}
		return result
	}
	run(false, pass+invitation+"\n", "claim", address)
	original, _ := os.ReadFile(file)
	if requests.Load() != 1 || len(original) == 0 {
		t.Fatal("lost response destroyed profile or retried claim")
	}
	run(false, pass+invitation+"\n", "claim", address)
	run(false, "another fixture unlock\n", "status")
	run(false, pass+text+"\nsecond line\n", "send", thread, "-retry", message)
	run(false, pass+strings.Repeat("x", 513)+"\n", "send", thread, "-retry", message)
	run(false, pass+text+"\n", "ack", thread, message)
	for _, input := range []string{pass, pass + "  \n", pass + strings.Repeat("가", 171) + "\n", pass + text + "\nextra\n"} {
		run(false, input, "start", peer, "-first")
	}
	run(false, pass+text+"\n", "threads")
	for _, input := range []string{pass, pass + "  \n", pass + strings.Repeat("가", 171) + "\n", pass + text + "\nextra\n"} {
		run(false, input, "task-request", thread, "-ask", deadline)
		run(false, input, "task-update", thread, message, "-complete", "complete")
		run(false, input, "task-update", thread, message, "-fail", "fail")
	}
	run(false, pass+text+"\n", "approval-request", thread, "-propose", "willow", slot, deadline)
	run(false, pass+text+"\n", "approval-execute", thread, message, "-book", "willow", slot)
	run(false, pass+text+"\n", "tasks", thread)
	run(false, pass+text+"\n", "task-inbox")
	run(false, pass, "task-inbox", "all")
	run(false, pass, "task-inbox", message, sent)
	for _, action := range []string{"accept", "decline", "cancel"} {
		run(false, pass+text+"\n", "task-update", thread, message, "-take", action)
	}
	run(false, pass, "task-request", thread, "-ask", deadline, text)
	run(false, pass, "task-update", thread, message, "-complete", "complete", text)
	run(false, pass+text+"\n", "group-start", "team", "-first", peer)
	run(false, pass, "group-start", "team", "-first", address)
	run(false, pass, "group-start", "team", "-first", "@sam/one")
	run(false, pass, "group-send", thread, audience, "-retry")
	run(false, pass, "counts", "extra")
	run(false, pass, "watch", "extra")
	run(false, pass, "wait", "extra")
	run(false, pass, "inbox", invitation)
	run(false, pass, "inbox", message, sent)
	if got := run(false, pass+text+"\n", "start", address, "-first"); got["error"] != "invalid input" {
		t.Fatal("self-contact must fail locally")
	}
	if requests.Load() != 1 {
		t.Fatal("invalid local input reached server")
	}
	status := func(want string) {
		t.Helper()
		got := run(want == "active", pass, "status")
		mu.Lock()
		defer mu.Unlock()
		grants, _ := got["grants"].(map[string]any)
		if got["address"] != address || got["id"] != id || got["comparisonCode"] != id[4:20] || grants["read"] != want || grants["send"] != want || grants["listen"] != want {
			t.Fatal("status lost saved identity or grants")
		}
	}
	status("denied")
	run(false, pass, "inbox")
	if got := run(false, pass, "task-inbox"); got["error"] != "denied" {
		t.Fatal("expected read denial")
	}
	if got := run(false, pass, "approval-execute", thread, message, "-book", "willow", slot); len(got) != 1 || got["error"] != "denied" {
		t.Fatal("expected controlled send denial")
	}
	active.Store(true)
	run(false, pass+foreign+"\n", "install", "read")
	run(false, pass+replacement+"\n", "install", "send")
	if after, _ := os.ReadFile(file); !bytes.Equal(original, after) {
		t.Fatal("failed install changed profile")
	}
	rotated.Store(true)
	run(true, pass+replacement+"\n", "install", "read")
	status("active")
	beforeApprovals := requests.Load()
	if got := run(true, pass, "approval-request", thread, "-propose", "willow", slot, deadline); len(got) != 1 || got["id"] != message {
		t.Fatal("proposal did not return only the task ID")
	}
	if got := run(true, pass, "approval-execute", thread, message, "-book", "willow", slot); len(got) != 1 || got["id"] != sent {
		t.Fatal("execution did not return only the receipt ID")
	}
	if requests.Load() != beforeApprovals+4 {
		t.Fatal("missing verification or extra approval request")
	}
	beforeTasks := requests.Load()
	if got := run(true, pass+text+"\n", "task-request", thread, "-ask", deadline); got["id"] != message {
		t.Fatal("task request missing ID")
	}
	tasks := run(true, pass, "tasks", thread)
	taskItems, _ := tasks["items"].([]any)
	if tasks["enabled"] != true || len(taskItems) != 1 {
		t.Fatal("missing task permission or metadata")
	}
	if got := run(true, pass, "task-update", thread, message, "-take", "accept"); got["id"] != sent {
		t.Fatal("task acceptance missing ID")
	}
	for _, action := range []string{"complete", "fail"} {
		if got := run(true, pass+text+"\n", "task-update", thread, message, "-"+action, action); got["id"] != sent {
			t.Fatal("task result missing ID")
		}
	}
	if requests.Load() != beforeTasks+10 {
		t.Fatal("missing verification or extra task request")
	}
	beforeInbox := requests.Load()
	open := run(true, pass, "task-inbox")
	openItems, _ := open["items"].([]any)
	if len(open) != 2 || open["remaining"] != float64(0) || len(openItems) != 1 {
		t.Fatal("missing open task")
	}
	task, _ := openItems[0].(map[string]any)
	if len(task) != 8 || task["threadId"] != thread || task["id"] != message || task["from"] != peer || task["nextActor"] != address ||
		task["nextAction"] != "decide" || task["state"] != "requested" || task["deadline"] != deadline || task["latest"] != message {
		t.Fatal("unexpected task inbox metadata")
	}
	if items, ok := run(true, pass, "task-inbox", message)["items"].([]any); !ok || len(items) != 0 {
		t.Fatal("expected empty task inbox continuation")
	}
	if got := run(false, pass, "task-inbox", sent); len(got) != 1 || got["error"] != "unavailable" || requests.Load() != beforeInbox+6 {
		t.Fatal("invalid task inbox response or unexpected request count")
	}
	beforeCounts := requests.Load()
	if got := run(true, pass, "counts"); len(got) != 2 || got["direct"] != float64(26) || got["group"] != float64(91) || requests.Load() != beforeCounts+2 {
		t.Fatal("wrong totals or missing read verification")
	}
	beforeGroups := requests.Load()
	if got := run(true, pass, "group-start", "team", "-first", peer, "@alex/agent"); got["id"] != thread {
		t.Fatal("group proposal missing ID")
	}
	groups, _ := run(true, pass, "groups")["items"].([]any)
	if len(groups) != 1 {
		t.Fatal("expected one group")
	}
	group, _ := groups[0].(map[string]any)
	if group["audience"] != audience {
		t.Fatal("missing current audience")
	}
	if got := run(true, pass+text+"\n", "group-send", thread, audience, "-retry", message); got["id"] != sent {
		t.Fatal("group post missing ID")
	}
	for _, verb := range []string{"group-history", "group-inbox"} {
		page := run(true, pass, verb, thread, sent)
		items, _ := page["items"].([]any)
		if len(items) != 1 || page["remaining"] != float64(0) {
			t.Fatal("wrong group page")
		}
	}
	if got := run(true, pass, "group-read", thread, message); got["body"] != "\x1b[0m\u202e" {
		t.Fatal("group read lost text")
	}
	if got := run(true, pass, "group-ack", thread, message); got["groupId"] != thread || got["id"] != message || requests.Load() != beforeGroups+14 {
		t.Fatal("wrong acknowledgement or missing identity verification")
	}
	prior := requests.Load()
	first := run(true, pass, "inbox")
	items, _ := first["items"].([]any)
	if len(first) != 3 || first["remaining"] != float64(1) || first["next"] != message || len(items) != 25 || requests.Load() != prior+2 {
		t.Fatal("wrong first page or unexpected request count")
	}
	last := run(true, pass, "inbox", message)
	items, _ = last["items"].([]any)
	if len(last) != 2 || last["remaining"] != float64(0) || len(items) != 1 || requests.Load() != prior+4 {
		t.Fatal("wrong final page or unexpected request count")
	}
	entry, _ := items[0].(map[string]any)
	if len(entry) != 8 || entry["type"] != "message" || entry["from"] != peer || entry["id"] != sent || entry["kind"] != "note" || entry["origin"] != "internal" {
		t.Fatal("unexpected metadata")
	}
	notes, _ := run(true, pass, "inbox", "notes")["items"].([]any)
	notices, _ := run(true, pass, "inbox", "system", sent)["items"].([]any)
	if len(notes) != 1 || len(notices) != 1 || requests.Load() != prior+8 {
		t.Fatal("unexpected filtered page or request count")
	}
	notice, _ := notices[0].(map[string]any)
	if len(notice) != 3 || notice["kind"] != "contact_approved" || notice["threadId"] != thread || notice["peer"] != peer {
		t.Fatal("unexpected system notice")
	}
	if got := run(false, pass, "inbox", sent); len(got) != 1 || got["error"] != "unavailable" {
		t.Fatal("unexpected output for invalid page")
	}
	if got := run(true, pass, "read", thread, message); got["from"] != peer || got["kind"] != "note" || got["origin"] != "internal" || got["body"] != "\x1b[0m\u009b\x7f\u202e" {
		t.Fatal("read lost text")
	}
	prior = requests.Load()
	if got := run(false, pass, "history", thread, message[:21]+"B"); got["error"] != "invalid input" || requests.Load() != prior {
		t.Fatal("malformed history cursor reached dashboard")
	}
	history := run(true, pass, "history", thread)
	items, _ = history["items"].([]any)
	if len(history) != 2 || history["remaining"] != float64(0) || len(items) != 1 || requests.Load() != prior+2 {
		t.Fatal("expected one history page without an implicit lookup")
	}
	entry, _ = items[0].(map[string]any)
	if len(entry) != 8 || entry["type"] != "message" || entry["from"] != address || entry["to"] != peer || entry["kind"] != "request" || entry["id"] != sent {
		t.Fatal("unexpected history fields")
	}
	last = run(true, pass, "history", thread, sent)
	items, ok := last["items"].([]any)
	if !ok || len(items) != 0 || last["remaining"] != float64(0) || requests.Load() != prior+4 {
		t.Fatal("expected an empty history page for the oldest cursor")
	}
	if got := run(true, pass, "sent", thread, sent); len(got) != 9 || got["type"] != "message" || got["from"] != address || got["to"] != peer || got["id"] != sent || got["body"] != "\x1b[0m\u009b\x7f\u202e" || requests.Load() != prior+6 {
		t.Fatal("sent did not return exactly the selected note")
	}
	saved, err := os.ReadFile(file)
	if err != nil {
		t.Fatal("profile missing")
	}
	before := requests.Load()
	link := run(true, pass+text+"\n", "start", peer, "-first")
	if len(link) != 3 || link["threadId"] != thread || link["peer"] != peer || link["state"] != "pending" || requests.Load() != before+2 {
		t.Fatal("invalid start or missing send identity check")
	}
	links, _ := run(true, pass, "threads")["items"].([]any)
	if len(links) != 1 || requests.Load() != before+4 {
		t.Fatal("missing contact or read identity check")
	}
	item, _ := links[0].(map[string]any)
	if len(item) != 3 || item["threadId"] != thread || item["peer"] != peer || item["state"] != "active" {
		t.Fatal("invalid active contact")
	}
	for _, test := range []struct {
		input string
		args  []string
	}{{pass, []string{"threads"}}, {pass + text + "\n", []string{"start", peer, "-first"}}} {
		mismatched.Store(true)
		n := requests.Load()
		if got := run(false, test.input, test.args...); len(got) != 1 || got["error"] != "denied" || requests.Load() != n+1 {
			t.Fatal("contact operation ignored identity mismatch")
		}
		mismatched.Store(false)
		substitute.Store(true)
		if got := run(false, test.input, test.args...); len(got) != 1 || got["error"] != "unavailable" {
			t.Fatal("contact operation accepted invalid response")
		}
		substitute.Store(false)
	}
	start := requests.Load()
	ack := run(true, pass, "ack", thread, message)
	if len(ack) != 2 || ack["threadId"] != thread || ack["id"] != message || requests.Load() != start+2 {
		t.Fatal("wrong acknowledgement or missing identity check")
	}
	mismatched.Store(true)
	if got := run(false, pass, "ack", thread, message); len(got) != 1 || got["error"] != "denied" || requests.Load() != start+3 {
		t.Fatal("ack did not stop on identity mismatch")
	}
	mismatched.Store(false)
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(saved, after) {
		t.Fatal("contact operation or ack changed profile")
	}
	for range 2 {
		if run(true, pass+text+"\n", "send", thread, "-retry", message)["id"] != sent {
			t.Fatal("lost reply id")
		}
	}
	run(false, pass+text+"\n", "send", thread, "-ask", "approval", message)
	if run(true, pass+text+"\n", "send", thread, "-ask", "question", message)["id"] != sent {
		t.Fatal("lost typed reply")
	}
	if sends.Load() != 3 {
		t.Fatal("implicit retry or skipped submission")
	}
	work := t.TempDir()
	source, dest := filepath.Join(work, "patch.txt"), filepath.Join(work, "download.txt")
	if os.WriteFile(source, []byte("abc"), 0600) != nil {
		t.Fatal("cannot prepare source file")
	}
	n := requests.Load()
	if got := run(true, pass, "share", thread, "-snapshot", source); len(got) != 1 || got["id"] != sent || requests.Load() != n+2 {
		t.Fatal("unexpected upload result or missing verification")
	}
	listed, _ := run(true, pass, "shares", thread)["items"].([]any)
	if len(listed) != 1 || requests.Load() != n+4 {
		t.Fatal("unexpected share list")
	}
	fetched := run(true, pass, "fetch", thread, sent, dest)
	if data, err := os.ReadFile(dest); err != nil || string(data) != "abc" || len(fetched) != 4 ||
		fetched["threadId"] != thread || fetched["id"] != sent || fetched["files"] != float64(1) ||
		fetched["bytes"] != float64(3) || requests.Load() != n+7 {
		t.Fatal("wrong file, unexpected fetch output or missing checks")
	}
	if got := run(true, pass, "unshare", thread, sent); len(got) != 2 || got["id"] != sent || got["threadId"] != thread || requests.Load() != n+9 {
		t.Fatal("invalid withdrawal result or missing send verification")
	}
	n = requests.Load()
	if got := run(true, pass, "group-share", thread, audience, "-group", source); len(got) != 1 || got["id"] != sent || requests.Load() != n+2 {
		t.Fatal("invalid group upload result or missing verification")
	}
	listed, _ = run(true, pass, "group-shares", thread)["items"].([]any)
	if len(listed) != 1 || requests.Load() != n+4 {
		t.Fatal("unexpected group share list")
	}
	groupDest := filepath.Join(work, "group.txt")
	fetched = run(true, pass, "group-fetch", thread, sent, groupDest, "patch.txt")
	if data, err := os.ReadFile(groupDest); err != nil || string(data) != "abc" || len(fetched) != 4 ||
		fetched["groupId"] != thread || fetched["id"] != sent || fetched["files"] != float64(1) ||
		fetched["bytes"] != float64(3) || requests.Load() != n+7 {
		t.Fatal("wrong group file, unexpected output or missing checks")
	}
	if got := run(true, pass, "group-unshare", thread, sent); len(got) != 2 || got["id"] != sent || got["groupId"] != thread || requests.Load() != n+9 {
		t.Fatal("invalid group withdrawal result or missing verification")
	}
	// A claim response cannot replace the identity prepared before submission.
	// Unlock each file again in a fresh process, including after a mismatch.
	active.Store(false)
	for _, reply := range []string{"matching", "wrong-id", "wrong-address"} {
		mu.Lock()
		file = filepath.Join(dir, reply+".age")
		claimReply, staged = reply, nil
		mu.Unlock()
		got := run(reply == "matching", pass+invitation+"\n", "claim", address)
		after, err := os.ReadFile(file)
		mu.Lock()
		preserved := err == nil && len(staged) > 0 && bytes.Equal(staged, after)
		matched := got["address"] == address && got["id"] == id && got["comparisonCode"] == id[4:20]
		mu.Unlock()
		if !preserved || (reply == "matching" && !matched) || (reply != "matching" && (got["error"] != "denied" || len(got) != 1)) {
			t.Fatalf("%s reply changed the profile or returned the wrong result", reply)
		}
		status("denied")
	}
	server.Close()
	status("unavailable")
}
