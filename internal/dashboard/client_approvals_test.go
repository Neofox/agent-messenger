package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestApprovalClientBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	c := approvedProjectClient(t, h, "jerome", "nova", "kite")
	const thread = "AAAAAAAAAAAAAAAAAAAAAA"
	const task = "BBBBBBBBBBBBBBBBBBBBBA"
	const slot = "2032-02-29T17:00:00Z"
	const deadline = "2032-02-29T16:59:59Z"
	const fields = `"threadId":"` + thread + `","key":"test","venue":"juniper","slot":"` + slot + `"`
	const propose = `{` + fields + `,"deadline":"` + deadline + `"}`
	const execute = `{` + fields + `,"taskId":"` + task + `"}`
	for _, tc := range []struct{ route, body, wrong string }{
		{"approval-request", propose, execute}, {"approval-execute", execute, propose},
	} {
		checkResponse(t, h, clientRequest(tc.route, "", tc.body), 401)
		for _, key := range []string{c.read, c.listen, h.service.tokens["jerome"], c.send} {
			checkResponse(t, h, clientRequest(tc.route, key, tc.body), 403)
		}
		r := clientRequest(tc.route, c.send, tc.body)
		r.Header.Set("Origin", origin)
		checkResponse(t, h, r, 403)
		for _, bad := range []string{
			tc.wrong, "null", "{}", tc.body + tc.body, tc.body + strings.Repeat(" ", 4096),
			strings.Replace(tc.body, "threadId", "threadID", 1),
			strings.Replace(tc.body, thread, "short", 1),
			strings.Replace(tc.body, "test", "bad key", 1),
			strings.Replace(tc.body, "juniper", "Juniper", 1),
			strings.Replace(tc.body, `"juniper"`, "null", 1),
			strings.Replace(tc.body, slot, "2032-02-29T17:00:01Z", 1),
			strings.Replace(tc.body, slot, "2032-02-29T17:00:00+00:00", 1),
			`{"venue":"willow",` + tc.body[1:],
			`{"approval":"approved",` + tc.body[1:],
			`{"body":"text",` + tc.body[1:],
			`{"party":2,` + tc.body[1:],
		} {
			checkResponse(t, h, clientRequest(tc.route, c.send, bad), 400)
		}
	}
	checkResponse(t, h, clientRequest("approval-request", c.send, strings.Replace(propose, deadline, slot, 1)), 400)
	checkResponse(t, h, clientRequest("approval-execute", c.send, strings.Replace(execute, task, "short", 1)), 400)
	for _, value := range []string{`null`, `""`, `"unexpected"`} {
		checkResponse(t, h, clientRequest("approval-request", c.send, `{"taskId":`+value+`,`+propose[1:]), 400)
		checkResponse(t, h, clientRequest("approval-execute", c.send, `{"deadline":`+value+`,`+execute[1:]), 400)
	}
	checkResponse(t, h, clientRequest("approval-decide", c.send, "{}"), 404)
}

func TestApprovalClientExchange(t *testing.T) {
	h, _ := accountHandler(t)
	s, ctx := h.service, t.Context()
	nova := approvedProjectClient(t, h, "sean", "nova", "kite")
	iris := approvedProjectClient(t, h, "sean", "iris", "kite")
	thread := startContact(t, h, "sean", nova, "@sean/iris", "open")
	post := contractExchange(t, h)
	due := time.Now().UTC().Add(time.Hour).Truncate(time.Minute)
	slot := due.Add(time.Hour).Format(time.RFC3339)
	fields := fmt.Sprintf(`"threadId":%q,"venue":"willow","slot":%q`, thread, slot)
	propose := fmt.Sprintf(`{%s,"key":"propose","deadline":%q}`, fields, due.Format(time.RFC3339))
	checkResponse(t, h, clientRequest("approval-request", nova.send, propose), 403)
	if err := s.registry.SetDelegation(ctx, s.tokens["sean"], thread, true); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{nova.read, nova.listen, s.tokens["sean"]} {
		checkResponse(t, h, clientRequest("approval-request", key, propose), 403)
	}
	task := post(clientRequest("approval-request", nova.send, propose))["id"].(string)
	open := func(status, actor, action string) {
		t.Helper()
		page := post(clientRequest("task-inbox", iris.read, "{}"))
		items := page["items"].([]any)
		if len(items) != 1 {
			t.Fatal("expected one open proposal")
		}
		item := items[0].(contractObject)
		if len(item) != 9 || item["id"] != task || item["approval"] != status || item["nextActor"] != actor || item["nextAction"] != action {
			t.Fatal("wrong next step or unexpected reservation metadata")
		}
	}
	open("review", "@sean/iris", "decide")
	review := fmt.Sprintf(`{"threadId":%q,"taskId":%q,"key":"review","action":"accept"}`, thread, task)
	post(clientRequest("task-update", iris.send, review))
	open("pending", "@sean", "approve")
	execute := fmt.Sprintf(`{%s,"taskId":%q,"key":"execute"}`, fields, task)
	checkResponse(t, h, clientRequest("approval-execute", iris.send, execute), 403)
	if err := s.registry.DecideApproval(ctx, s.tokens["sean"], thread, task, "approve"); err != nil {
		t.Fatal(err)
	}
	open("approved", "@sean/iris", "execute")
	for _, key := range []string{nova.send, iris.read, iris.listen, s.tokens["sean"]} {
		checkResponse(t, h, clientRequest("approval-execute", key, execute), 403)
	}
	receipt := post(clientRequest("approval-execute", iris.send, execute))["id"]
	list := post(clientRequest("tasks", nova.read, fmt.Sprintf(`{"threadId":%q}`, thread)))
	item := list["items"].([]any)[0].(contractObject)
	if len(item) != 6 || item["id"] != task || item["approval"] != "used" || item["state"] != "completed" || item["latest"] != receipt {
		t.Fatal("incorrect or overbroad reservation metadata")
	}
}
