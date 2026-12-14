package clientapi

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestRunnerRequestReplyDepth(t *testing.T) {
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	var req RunnerRequest
	if err := json.Unmarshal([]byte(`{"threadId":"AAAAAAAAAAAAAAAAAAAAAA","mode":"reply","maxDepth":4}`), &req); err != nil || !req.Valid() {
		t.Fatal("expected reply selection at depth 4", err)
	}
	for _, depth := range []int{-1, 0, 5} {
		req.MaxDepth = depth
		if req.Valid() {
			t.Error("accepted reply depth", depth)
		}
	}
	req.MaxDepth = 1
	req.After = id
	if !req.Valid() {
		t.Error("invalid reply cursor")
	}
	req.ID = id
	if req.Valid() {
		t.Error("accepted exact recheck with cursor")
	}
	req.After = ""
	if !req.Valid() {
		t.Error("invalid exact recheck")
	}
	for _, mode := range []string{"draft", "task"} {
		req.Mode = mode
		if req.Valid() {
			t.Error("accepted maxDepth for", mode)
		}
	}
}

func TestRunnerReplyValidation(t *testing.T) {
	req := RunnerReply{
		ThreadID: "AAAAAAAAAAAAAAAAAAAAAA", ID: "BBBBBBBBBBBBBBBBBBBBBQ",
		ReadDigest:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8",
		ListenDigest: "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8",
		Body:         strings.Repeat("a", 512), MaxDepth: 2,
	}
	if !req.Valid() {
		t.Fatal("valid reply denied")
	}
	for name, change := range map[string]func(*RunnerReply){
		"thread":        func(r *RunnerReply) { r.ThreadID = "" },
		"source":        func(r *RunnerReply) { r.ID = "" },
		"empty":         func(r *RunnerReply) { r.Body = " " },
		"oversize":      func(r *RunnerReply) { r.Body += "a" },
		"read":          func(r *RunnerReply) { r.ReadDigest += "=" },
		"listen":        func(r *RunnerReply) { r.ListenDigest = "" },
		"repeat":        func(r *RunnerReply) { r.ListenDigest = r.ReadDigest },
		"missing depth": func(r *RunnerReply) { r.MaxDepth = 0 },
		"excess depth":  func(r *RunnerReply) { r.MaxDepth = 5 },
	} {
		bad := req
		change(&bad)
		if bad.Valid() {
			t.Error("accepted invalid reply", name)
		}
	}
}
