package dashboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRunnerItemBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	a := approvedClient(t, h, "jerome", "a")
	b := approvedClient(t, h, "jerome", "b")
	c := approvedClient(t, h, "jerome", "c")
	thread := startContact(t, h, "jerome", a, "@jerome/b", "open")
	fields := fmt.Sprintf(`{"threadId":%q,`, thread)
	draft := fields + `"mode":"draft"}`
	checkResponse(t, h, clientRequest("runner-item", "", draft), 401)
	for _, token := range []string{b.listen, b.send, c.read, h.service.tokens["jerome"]} {
		checkResponse(t, h, clientRequest("runner-item", token, draft), 403)
	}
	const id = `"AAAAAAAAAAAAAAAAAAAAAA"`
	for _, input := range []string{
		"null", "{}", `{"mode":"draft"}`, `{"threadId":"bad","mode":"draft"}`,
		fields + `"mode":"notify"}`,
		fields + `"mode":"task"}`,
		fields + `"mode":"task","id":"bad"}`,
		fields + `"mode":"task","after":` + id + `}`,
		fields + `"mode":"task","after":` + id + `,"id":` + id + `}`,
		fields + `"mode":"draft","after":` + id + `,"id":` + id + `}`,
		fields + `"mode":"draft","after":null}`,
		fields + `"mode":"draft","after":"bad"}`,
		fields + `"mode":"draft","id":""}`,
		fields + `"mode":"draft","id":"bad"}`,
		fields + `"mode":"draft","ack":true}`,
		fields + `"mode":"draft","maxDepth":0}`,
		fields + `"mode":"draft","maxDepth":null}`,
		fields + `"mode":"task","id":` + id + `,"maxDepth":1}`,
		fields + `"mode":"reply"}`,
		fields + `"mode":"reply","maxDepth":null}`,
		fields + `"mode":"reply","maxDepth":0}`,
		fields + `"mode":"reply","maxDepth":5}`,
		fields + `"mode":"reply","maxDepth":"2"}`,
		fields + `"mode":"reply","maxDepth":2,"id":` + id + `,"after":` + id + `}`,
		fields + `"mode":"reply","maxDepth":2,"id":null}`,
	} {
		checkResponse(t, h, clientRequest("runner-item", b.read, input), 400)
	}
}

func (c testClient) runnerReply(thread, id, body string) string {
	return fmt.Sprintf(`{"threadId":%q,"id":%q,"body":%q,"readDigest":%q,"listenDigest":%q,"maxDepth":2}`,
		thread, id, body, clientDigest(c.read), clientDigest(c.listen))
}

func TestRunnerReplyBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	a := approvedClient(t, h, "jerome", "a")
	b := approvedClient(t, h, "jerome", "b")
	thread := startContact(t, h, "jerome", a, "@jerome/b", "open")
	post := contractExchange(t, h)
	scan := fmt.Sprintf(`{"threadId":%q,"mode":"reply","maxDepth":2}`, thread)
	items := post(clientRequest("runner-item", b.read, scan))["items"].([]any)
	if len(items) != 1 {
		t.Fatal("missing opening message")
	}
	id := items[0].(contractObject)["id"].(string)
	exact := fmt.Sprintf(`{"threadId":%q,"mode":"reply","maxDepth":2,"id":%q}`, thread, id)
	if got := post(clientRequest("runner-item", b.read, exact))["items"]; !reflect.DeepEqual(items, got) {
		t.Fatal("source changed")
	}
	text := strings.Repeat("🟢", 128)
	raw := b.runnerReply(thread, id, text)
	checkResponse(t, h, clientRequest("runner-reply", "", raw), 401)
	for _, key := range []string{a.send, b.read, b.listen, h.service.tokens["jerome"]} {
		checkResponse(t, h, clientRequest("runner-reply", key, raw), 403)
	}
	for _, bad := range []string{
		"null", "{}", b.runnerReply(thread, id, " "), b.runnerReply(thread, id, text+"x"),
		b.runnerReply(thread, "bad", text), b.runnerReply("bad", id, text),
		strings.Replace(raw, clientDigest(b.read), "bad", 1),
		strings.Replace(raw, clientDigest(b.listen), clientDigest(b.read), 1),
		strings.Replace(raw, `"maxDepth":2`, `"maxDepth":null`, 1),
		strings.Replace(raw, `"maxDepth":2`, `"maxDepth":5`, 1),
		raw[:len(raw)-1] + `,"key":"retry"}`,
		raw[:len(raw)-1] + `,"maxDepth":2}`,
		raw + strings.Repeat(" ", 4097-len(raw)),
	} {
		checkResponse(t, h, clientRequest("runner-reply", b.send, bad), 400)
	}
	for _, bad := range []string{
		strings.Replace(raw, clientDigest(b.read), clientDigest(a.read), 1),
		strings.Replace(raw, clientDigest(b.listen), clientDigest(a.listen), 1),
	} {
		checkResponse(t, h, clientRequest("runner-reply", b.send, bad), 403)
	}
	out := post(clientRequest("runner-reply", b.send, raw+strings.Repeat(" ", 4096-len(raw))))
	checkResponse(t, h, clientRequest("runner-reply", b.send, raw), 403)
	checkResponse(t, h, clientRequest("runner-item", b.read, exact), 403)
	if got := post(clientRequest("runner-item", b.read, scan))["items"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatal("answered source still selected")
	}
	read := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, out["id"])
	if got := post(clientRequest("read", a.read, read)); got["body"] != text || got["replyTo"] != id || got["type"] != "message" {
		t.Fatal("reply was not a linked message")
	}
	if got := post(clientRequest("counts", b.read, "{}")); got["direct"] != float64(1) {
		t.Fatal("reply acknowledged its source")
	}
}

func TestRunnerItemDraft(t *testing.T) {
	h, _ := accountHandler(t)
	s, ctx := h.service, t.Context()
	a := approvedClient(t, h, "jerome", "a")
	b := approvedClient(t, h, "sean", "b")
	thread := startContact(t, h, "jerome", a, "@sean/b", "open")
	post := contractExchange(t, h)
	draft := fmt.Sprintf(`{"threadId":%q,"mode":"draft"}`, thread)
	checkResponse(t, h, clientRequest("runner-item", b.read, draft), 403)
	if err := s.registry.DecidePair(ctx, s.tokens["sean"], thread, "accept"); err != nil {
		t.Fatal(err)
	}
	items := post(clientRequest("runner-item", b.read, draft))["items"].([]any)
	if len(items) != 1 {
		t.Fatal("missing opening note")
	}
	first := items[0].(contractObject)
	id := first["id"].(string)
	if !reflect.DeepEqual(first, contractObject{"threadId": thread, "id": id, "body": "note"}) {
		t.Fatal("expected only the pending note")
	}
	after := fmt.Sprintf(`{"threadId":%q,"mode":"draft","after":%q}`, thread, id)
	exact := fmt.Sprintf(`{"threadId":%q,"mode":"draft","id":%q}`, thread, id)
	for _, req := range []string{exact, after} {
		checkResponse(t, h, clientRequest("runner-item", a.read, req), 403)
	}
	next, err := s.registry.SendTypedDirect(ctx, a.send, thread, "next", "hello", id, "question")
	if err != nil {
		t.Fatal(err)
	}
	if got := post(clientRequest("runner-item", b.read, exact))["items"]; !reflect.DeepEqual(got, []any{first}) {
		t.Fatal("source was changed or acknowledged by runner")
	}
	if err := s.registry.ClientAck(ctx, b.read, thread, id); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("runner-item", b.read, exact), 403)
	for _, req := range []string{draft, after} {
		got := post(clientRequest("runner-item", b.read, req))["items"]
		if !reflect.DeepEqual(got, []any{contractObject{"id": next, "threadId": thread, "body": "hello"}}) {
			t.Fatal("did not advance to the pending question")
		}
	}
	if got := post(clientRequest("runner-item", a.read, draft))["items"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatal("expected empty incoming queue for sender")
	}
	if err := s.registry.SetAutomationStop(ctx, s.tokens["jerome"], "thread", thread, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.registry.ClientRead(ctx, b.read, thread, next); err != nil {
		t.Fatal("stop should preserve ordinary reads", err)
	}
	checkResponse(t, h, clientRequest("runner-item", b.read, draft), 403)
	checkResponse(t, h, clientRequest("runner-item", b.read, fmt.Sprintf(`{"threadId":%q,"mode":"draft","id":%q}`, thread, next)), 403)
}

func TestRunnerItemTask(t *testing.T) {
	h, _ := accountHandler(t)
	s, ctx := h.service, t.Context()
	a := approvedProjectClient(t, h, "jerome", "a", "kite")
	b := approvedProjectClient(t, h, "jerome", "b", "kite")
	thread := startContact(t, h, "jerome", a, "@jerome/b", "open")
	if err := s.registry.SetDelegation(ctx, s.tokens["jerome"], thread, true); err != nil {
		t.Fatal(err)
	}
	due := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	id, err := s.registry.RequestTask(ctx, a.send, thread, "ask", due, "review")
	if err != nil {
		t.Fatal(err)
	}
	request := fmt.Sprintf(`{"threadId":%q,"mode":"task","id":%q}`, thread, id)
	checkResponse(t, h, clientRequest("runner-item", b.read, request), 403)
	if _, err := s.registry.UpdateTask(ctx, b.send, thread, id, "yes", "accept", ""); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("runner-item", a.read, request), 403)
	if err := s.registry.ClientAck(ctx, b.read, thread, id); err != nil {
		t.Fatal(err)
	}
	items := contractExchange(t, h)(clientRequest("runner-item", b.read, request))["items"]
	want := []any{contractObject{"id": id, "threadId": thread, "deadline": due, "body": "review"}}
	if !reflect.DeepEqual(items, want) {
		t.Fatal("expected exact accepted task with original deadline")
	}
	if _, err := s.registry.UpdateTask(ctx, a.send, thread, id, "stop", "cancel", ""); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("runner-item", b.read, request), 403)
}
