package dashboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTaskClientBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	c := approvedProjectClient(t, h, "jerome", "writer", "kite")
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	const list = `{"threadId":"` + id + `"}`
	const ask = `{"threadId":"` + id + `","key":"ask","body":"please review","deadline":"2030-01-10T00:00:00Z"}`
	const act = `{"threadId":"` + id + `","taskId":"` + id + `","action":"accept","key":"ok"}`
	for _, tt := range []struct{ route, body, key, wrong string }{
		{"tasks", list, c.read, c.send}, {"task-request", ask, c.send, c.read}, {"task-update", act, c.send, c.read},
	} {
		checkResponse(t, h, clientRequest(tt.route, "", tt.body), 401)
		for _, key := range []string{c.listen, tt.wrong, h.service.tokens["jerome"]} {
			checkResponse(t, h, clientRequest(tt.route, key, tt.body), 403)
		}
		r := clientRequest(tt.route, tt.key, tt.body)
		r.Header.Set("Origin", "http://"+authHost)
		checkResponse(t, h, r, 403)
		for _, body := range []string{"{}", "null", tt.body + tt.body, strings.Replace(tt.body, id, "short", 1), `{"enabled":true,` + tt.body[1:], `{"threadId":"` + id + `",` + tt.body[1:]} {
			checkResponse(t, h, clientRequest(tt.route, tt.key, body), 400)
		}
	}
	for _, bad := range []string{"2026-02-30T00:00:00Z", "2030-01-10", "2030-01-10T00:00:00+00:00", "2030-01-10T00:00:00.123Z", ""} {
		checkResponse(t, h, clientRequest("task-request", c.send, strings.Replace(ask, "2030-01-10T00:00:00Z", bad, 1)), 400)
	}
	for _, bad := range []string{strings.Replace(act, "accept", "approve", 1), strings.Replace(act, "accept", "complete", 1),
		strings.Replace(act, "accept", "fail", 1), `{"result":"forged",` + act[1:], `{"result":null,` + act[1:],
		`{"result":"",` + act[1:], strings.Replace(act, `"ok"`, `"."`, 1),
		`{"result":"   ",` + strings.Replace(act, "accept", "complete", 1)[1:],
		`{"result":"` + strings.Repeat("山", 171) + `",` + strings.Replace(act, "accept", "fail", 1)[1:]} {
		checkResponse(t, h, clientRequest("task-update", c.send, bad), 400)
	}
}

func TestTaskOwnerAndClient(t *testing.T) {
	h, codes := accountHandler(t)
	jerome := ownerSession(t, h, "jerome", codes["jerome"])
	sean := ownerSession(t, h, "sean", codes["sean"])
	view := func() accountView { return viewAccount(t, h, jerome, jeromePath, "") }
	writer := approvedProjectClient(t, h, "jerome", "writer", "kite")
	reader := approvedProjectClient(t, h, "jerome", "reader", "kite")
	third := approvedProjectClient(t, h, "jerome", "third", "kite")
	thread := startContact(t, h, "jerome", writer, "@jerome/reader", "opening")
	post := contractExchange(t, h)
	list := fmt.Sprintf(`{"threadId":%q}`, thread)
	deadline := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	ask := func(key string) string {
		return fmt.Sprintf(`{"threadId":%q,"deadline":%q,"key":%q,"body":"synthetic request"}`, thread, deadline, key)
	}
	const enable = `"kind":"enableDelegation","threadId":%q`
	const disable = `"kind":"disableDelegation","threadId":%q`
	before := view()
	if !reflect.DeepEqual(post(clientRequest("tasks", reader.read, list)), contractObject{"enabled": false, "items": []any{}}) {
		t.Fatal("unexpected default delegation")
	}
	checkResponse(t, h, clientRequest("task-request", writer.send, ask("first")), 403)
	checkResponse(t, h, sean.request(seanPath+"/actions", viewAccount(t, h, sean, seanPath, "").action(enable, thread)), 403)
	checkResponse(t, h, jerome.request(actions, before.action(enable+`,"body":"approve"`, thread)), 400)
	enabled := viewAccount(t, h, jerome, actions, before.action(enable, thread))
	if enabled.Events[len(enabled.Events)-1].Kind != "delegation_enabled" {
		t.Fatal("missing delegation event")
	}
	checkResponse(t, h, jerome.request(actions, before.action(disable, thread)), 409)
	checkResponse(t, h, clientRequest("tasks", third.read, list), 403)
	checkResponse(t, h, clientRequest("task-request", third.send, ask("first")), 403)

	counts := func(c testClient) float64 { return post(clientRequest("counts", c.read, "{}"))["direct"].(float64) }
	id := post(clientRequest("task-request", writer.send, ask("first")))["id"].(string)
	if counts(reader) != 2 || counts(writer) != 0 {
		t.Fatal("task delivery count")
	}
	act := func(action, extra string) string {
		return fmt.Sprintf(`{"threadId":%q,"taskId":%q,"key":%q,"action":%q%s}`, thread, id, action, action, extra)
	}
	checkResponse(t, h, clientRequest("task-update", writer.send, act("accept", "")), 403)
	post(clientRequest("task-update", reader.send, act("accept", "")))
	complete := act("complete", `,"result":"synthetic result"`)
	latest := post(clientRequest("task-update", reader.send, complete))["id"]
	if latest == id || post(clientRequest("task-update", reader.send, complete))["id"] != latest || counts(writer) != 2 {
		t.Fatal("completion retry or counts")
	}
	want := contractObject{"enabled": true, "items": []any{contractObject{"id": id, "from": "@jerome/writer", "latest": latest, "deadline": deadline, "state": "completed"}}}
	if !reflect.DeepEqual(post(clientRequest("tasks", writer.read, list)), want) || !reflect.DeepEqual(post(clientRequest("tasks", reader.read, list)), want) {
		t.Fatal("status metadata mismatch")
	}
	target := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, latest)
	if got := post(clientRequest("read", writer.read, target)); got["body"] != "synthetic result" || got["replyTo"] != id {
		t.Fatal("missing linked result")
	}
	post(clientRequest("task-request", writer.send, ask("second")))
	now := view()
	stop := viewAccount(t, h, jerome, actions, now.action(disable, thread))
	if stop.Events[len(stop.Events)-1].Kind != "delegation_disabled" || counts(reader) != 3 {
		t.Fatal("stopping delegation changed existing mail")
	}
	checkResponse(t, h, clientRequest("task-request", writer.send, ask("third")), 403)
	items := post(clientRequest("tasks", writer.read, list))["items"].([]any)
	if len(items) != 2 || items[0].(contractObject)["state"] != "completed" || items[1].(contractObject)["state"] != "stopped" {
		t.Fatal("wrong terminal states")
	}
	if len(stop.Clients) != 1 || stop.Clients[0].Delegation == nil {
		t.Fatal("missing owner task projection")
	}
	projected := stop.Clients[0].Delegation
	if projected.Enabled || len(projected.Items) != 2 || projected.Items[0].Latest != latest || projected.Items[1].State != "stopped" {
		t.Fatal("unexpected task state on owner readback")
	}
	if strings.Contains(checkResponse(t, h, sean.request(seanPath, ""), 200).Body.String(), `"delegation"`) {
		t.Fatal("other owner saw task metadata")
	}
	post(clientRequest("send", writer.send, fmt.Sprintf(`{"threadId":%q,"key":"chat","body":"ordinary"}`, thread)))
}

func TestTaskExcludesHousehold(t *testing.T) {
	h, codes := accountHandler(t)
	owner := ownerSession(t, h, "jerome", codes["jerome"])
	a := approvedClient(t, h, "jerome", "writer")
	b := approvedClient(t, h, "jerome", "reader")
	thread := startContact(t, h, "jerome", a, "@jerome/reader", "opening")
	checkResponse(t, h, clientRequest("tasks", b.read, fmt.Sprintf(`{"threadId":%q}`, thread)), 403)
	if strings.Contains(checkResponse(t, h, owner.request(jeromePath, ""), 200).Body.String(), `"delegation"`) {
		t.Fatal("Household task permission exposed")
	}
	checkResponse(t, h, owner.request(actions, viewAccount(t, h, owner, jeromePath, "").action(`"kind":"enableDelegation","threadId":%q`, thread)), 403)
	if (Action{Kind: "enableDelegation", ThreadID: thread, Version: 1}).valid(false) {
		t.Fatal("demo enabled delegation")
	}
}
