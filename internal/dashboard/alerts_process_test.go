//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPProcessInboxAlerts(t *testing.T) {
	const uri = "agent-messenger://inbox/counts"
	ctx, s, _, enroll := prepareMCPProcess(t)
	owner := s.http.Handler.(handler).service
	nova := enroll("jerome", "nova", "kite")
	iris := enroll("jerome", "iris", "kite")
	sender := nova.launch(t, ctx, "")
	r := iris.unlockPipe(t)
	defer r.Close()
	cmd := exec.CommandContext(ctx, filepath.Join(iris.dir, "agent-mcp"), "-alerts", "-profile", iris.file, "-port", iris.port, "-address", iris.address)
	cmd.ExtraFiles = []*os.File{r}
	updates := make(chan string, 8)
	client := mcp.NewClient(&mcp.Implementation{Name: "rehearsal", Version: "1"}, &mcp.ClientOptions{
		Logger: slog.New(slog.DiscardHandler),
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) {
			select {
			case updates <- req.Params.URI:
			default:
				t.Error("unexpected extra updates")
			}
		},
	})
	// Subscribe is asynchronous in the current SDK. Wait for the actual
	// acknowledgement before changing the inbox.
	ready := make(chan struct{}, 1)
	client.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if ack, ok := req.GetParams().(*mcp.SubscriptionsAcknowledgedParams); ok && len(ack.Notifications.ResourceSubscriptions) == 1 && ack.Notifications.ResourceSubscriptions[0] == uri {
				ready <- struct{}{}
			}
			return next(ctx, method, req)
		}
	})
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 2 * time.Second}, nil)
	if err != nil {
		t.Fatal("MCP connection failed")
	}
	t.Cleanup(func() {
		if session.Close() != nil {
			t.Error("MCP process failed to exit cleanly")
		}
	})
	reader := mcpHost{t: t, ctx: ctx, session: session}
	list, err := session.ListResources(ctx, nil)
	caps := session.InitializeResult().Capabilities.Resources
	if err != nil || len(list.Resources) != 1 || list.Resources[0].URI != uri || caps == nil || !caps.Subscribe {
		t.Fatal("missing subscribable count resource")
	}
	if session.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}) != nil {
		t.Fatal("subscribe")
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("missing listen acknowledgement")
	}
	read := func(want string) {
		t.Helper()
		resource, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if want == "" {
			if err == nil {
				t.Fatal("unexpected resource after read revocation")
			}
			return
		}
		if err != nil || len(resource.Contents) != 1 || resource.Contents[0].URI != uri || resource.Contents[0].MIMEType != "application/json" || resource.Contents[0].Text != want {
			t.Fatal("unexpected counts")
		}
	}
	updated := func() {
		t.Helper()
		select {
		case got := <-updates:
			if got != uri {
				t.Fatal("unexpected update URI")
			}
		case <-time.After(6 * time.Second):
			t.Fatal("missing resource update")
		}
	}
	link := sender.call("start", mcpArgs{"peer": iris.address, "key": "open", "body": "synthetic private note"})
	read(`{"direct":0,"group":0}`)
	applyOwner(t, owner, "jerome", Action{Kind: "allow", ThreadID: link.ThreadID}, nil)
	updated()
	read(`{"direct":1,"group":0}`)
	group := sender.call("group-start", map[string]any{"name": "review", "key": "proposal", "peers": []string{iris.address}}).ID
	applyOwner(t, owner, "jerome", Action{Kind: "approveGroup", GroupID: group}, nil)
	audience := sender.list("groups", 1)[0].Audience
	sender.call("group-send", mcpArgs{"groupId": group, "audience": audience, "key": "post", "body": "synthetic private post"})
	updated()
	read(`{"direct":1,"group":1}`)
	note := reader.list("inbox", 1)[0]
	reader.call("ack", mcpArgs{"threadId": link.ThreadID, "id": note.ID})
	updated()
	read(`{"direct":0,"group":1}`)
	applyOwner(t, owner, "jerome", Action{Kind: "revoke", AgentID: iris.id, Scope: "read"}, nil)
	read("")
	reader.denied("counts", mcpArgs{})
	sender.call("send", mcpArgs{"threadId": link.ThreadID, "key": "again", "body": "second synthetic note"})
	updated()
	read("")
	applyOwner(t, owner, "jerome", Action{Kind: "revoke", AgentID: iris.id, Scope: "listen"}, nil)
	updated()
	if session.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}) != nil {
		t.Fatal("unsubscribe")
	}
}
