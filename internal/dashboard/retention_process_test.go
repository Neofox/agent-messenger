//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"agent-messenger/internal/identity"
)

func TestMCPProcessRetention(t *testing.T) {
	ctx, s, dir, enroll := prepareMCPProcess(t)
	a := enroll("jerome", "nova", "household")
	b := enroll("sean", "luna", "household")
	sender := a.launch(t, ctx, "")
	reader := b.launch(t, ctx, "")
	service := s.http.Handler.(handler).service
	thread := sender.call("start", mcpArgs{"peer": b.address, "key": "start", "body": "synthetic request"}).ThreadID
	applyOwner(t, service, "jerome", Action{Kind: "allow", ThreadID: thread}, nil)
	applyOwner(t, service, "sean", Action{Kind: "accept", ThreadID: thread}, nil)
	first := reader.list("inbox", 1)[0].ID
	post := mcpArgs{"threadId": thread, "key": "review", "body": "synthetic review"}
	id := sender.call("send", post).ID
	share := sender.call("share", map[string]any{"threadId": thread, "key": "file", "kind": "file", "name": "draft.txt",
		"files": []mcpArgs{{"path": "draft.txt", "text": "draft"}}}).ID
	reply := reader.call("send", mcpArgs{"threadId": thread, "key": "answer", "body": "synthetic answer", "replyTo": id}).ID

	// The first note exceeds the default period. All later posts, including
	// Sean's reply, are the same age for the two policy changes below.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	editRegistry(t, dir, fmt.Sprintf("UPDATE direct_messages SET at_ns = at_ns - (CASE WHEN first_note THEN 31 ELSE 2 END) * %d", 24*time.Hour))
	s = restartMCPDashboard(t, s, dir, a.port)
	reader.denied("read", mcpArgs{"threadId": thread, "id": first})
	get := mcpArgs{"threadId": thread, "id": share, "path": "draft.txt"}
	if reader.call("fetch", get).Text != "draft" || sender.list("inbox", 1)[0].ID != reply {
		t.Fatal("restart lost recent content")
	}

	service = s.http.Handler.(handler).service
	applyOwner(t, service, "jerome", Action{Kind: "setRetention", Retention: identity.Retention{Messages: "30d", Files: "1d"}}, nil)
	reader.denied("fetch", get)
	b.transfer(t, ctx, "denied", "fetch", thread, share, filepath.Join(t.TempDir(), "copy"))
	target := mcpArgs{"threadId": thread, "id": id}
	if reader.call("read", mcpArgs{"threadId": thread, "id": share}).Attachment != "removed" || reader.call("read", target).Body != post["body"] {
		t.Fatal("file expiry changed the notes or left a live attachment")
	}

	applyOwner(t, service, "jerome", Action{Kind: "setRetention", Retention: identity.Retention{Messages: "1d", Files: "1d"}}, nil)
	reader.list("inbox", 0)
	reader.denied("read", target)
	reader.denied("ack", target)
	reader.denied("history", mcpArgs{"threadId": thread, "before": id})
	reader.denied("inbox", mcpArgs{"after": id})
	reader.denied("send", mcpArgs{"threadId": thread, "key": "late", "body": "synthetic late", "replyTo": id})
	sender.denied("send", post)
	sender.denied("sent", target)
	b.transfer(t, ctx, "denied", "read", thread, id)
	a.transfer(t, ctx, "denied", "sent", thread, id)
	if history := reader.call("history", mcpArgs{"threadId": thread}); len(history.Items) != 1 || history.Items[0].ID != reply {
		t.Fatal("expected only Sean's reply in history")
	}

	fresh := sender.call("send", mcpArgs{"threadId": thread, "key": "next", "body": "synthetic next"}).ID
	restartMCPDashboard(t, s, dir, a.port)
	reader.denied("read", target)
	if got := sender.call("read", mcpArgs{"threadId": thread, "id": reply}); got.Body != "synthetic answer" || got.ReplyTo != id {
		t.Fatal("expiry lost the other owner's reply or its reference")
	}
	if reader.list("inbox", 1)[0].ID != fresh {
		t.Fatal("expected only the new delivery after restart")
	}
}
