package dashboard

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestRunnerItemBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	a := approvedClient(t, h, "alex", "a")
	b := approvedClient(t, h, "alex", "b")
	c := approvedClient(t, h, "alex", "c")
	thread := startContact(t, h, "alex", a, "@alex/b", "open")
	fields := fmt.Sprintf(`{"threadId":%q,`, thread)
	draft := fields + `"mode":"draft"}`
	checkResponse(t, h, clientRequest("runner-item", "", draft), 401)
	for _, token := range []string{b.listen, b.send, c.read, h.service.tokens["alex"]} {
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
	} {
		checkResponse(t, h, clientRequest("runner-item", b.read, input), 400)
	}
}

func TestRunnerItemDraft(t *testing.T) {
	h, _ := accountHandler(t)
	s, ctx := h.service, t.Context()
	a := approvedClient(t, h, "alex", "a")
	b := approvedClient(t, h, "sam", "b")
	thread := startContact(t, h, "alex", a, "@sam/b", "open")
	post := contractExchange(t, h)
	draft := fmt.Sprintf(`{"threadId":%q,"mode":"draft"}`, thread)
	checkResponse(t, h, clientRequest("runner-item", b.read, draft), 403)
	if err := s.registry.DecidePair(ctx, s.tokens["sam"], thread, "accept"); err != nil {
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
	if err := s.registry.SetAutomationStop(ctx, s.tokens["alex"], "thread", thread, true); err != nil {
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
	a := approvedProjectClient(t, h, "alex", "a", "kite")
	b := approvedProjectClient(t, h, "alex", "b", "kite")
	thread := startContact(t, h, "alex", a, "@alex/b", "open")
	if err := s.registry.SetDelegation(ctx, s.tokens["alex"], thread, true); err != nil {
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
