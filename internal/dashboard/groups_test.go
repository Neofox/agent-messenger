package dashboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"agent-messenger/internal/clientapi"
)

func TestGroupBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	a := approvedClient(t, h, "jerome", "writer")
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	const list = `{"groupId":"` + id + `"}`
	const target = `{"groupId":"` + id + `","id":"` + id + `"}`
	const start = `{"name":"review","key":"one","peers":["@jerome/reader"]}`
	const send = `{"groupId":"` + id + `","audience":"` + id + `","key":"two","body":"draft"}`
	for route, body := range map[string]string{"group-start": start, "groups": "{}", "group-send": send, "group-inbox": list, "group-history": list, "group-read": target, "group-ack": target} {
		for _, bad := range []string{"null", body + body, body + strings.Repeat(" ", 4096), `{"threadId":"` + id + `",` + body[1:], `{"owner":"jerome"}`} {
			checkResponse(t, h, clientRequest(route, a.read, bad), 400)
		}
		checkResponse(t, h, clientRequest(route, "", body), 401)
		checkResponse(t, h, clientRequest(route, a.listen, body), 403)
		if route == "groups" {
			continue
		}
		checkResponse(t, h, clientRequest(route, a.read, "{}"), 400)
		checkResponse(t, h, clientRequest(route, a.read, body), 403)
		if route != "group-start" {
			checkResponse(t, h, clientRequest(route, a.read, strings.Replace(body, id, id[:21]+"B", 1)), 400)
		}
	}
	for _, pair := range [][2]string{{"group-inbox", "after"}, {"group-history", "before"}, {"group-send", "replyTo"}} {
		body := list
		if pair[0] == "group-send" {
			body = send
		}
		for _, v := range []string{`""`, "null", "0", `"invalid"`, `"AAAAAAAAAAAAAAAAAAAAAB"`} {
			checkResponse(t, h, clientRequest(pair[0], a.read, fmt.Sprintf(`{%q:%s,%s`, pair[1], v, body[1:])), 400)
		}
	}
	for _, peers := range []string{"null", "[]", `[""]`, `["reader"]`, `["@jerome/reader","@jerome/reader"]`, `["@jerome/a","@jerome/b","@jerome/c","@jerome/d","@jerome/e","@jerome/f","@jerome/g","@jerome/h"]`} {
		checkResponse(t, h, clientRequest("group-start", a.send, strings.Replace(start, `["@jerome/reader"]`, peers, 1)), 400)
	}
	checkResponse(t, h, clientRequest("group-start", a.send, strings.Replace(start, "review", "Review", 1)), 400)
	checkResponse(t, h, clientRequest("group-send", a.send, strings.Replace(send, "draft", strings.Repeat("あ", 171), 1)), 400)
	checkResponse(t, h, clientRequest("group-send", a.send, strings.Replace(send, `"audience":"`+id+`",`, "", 1)), 400)
}

func TestGroupOwnerAndAgentContract(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	jerome := func() accountView { return viewAccount(t, h, a, jeromePath, "") }
	sean := func() accountView { return viewAccount(t, h, b, seanPath, "") }
	writer := approvedProjectClient(t, h, "jerome", "writer", "kite")
	reader := approvedProjectClient(t, h, "jerome", "reader", "kite")
	third := approvedProjectClient(t, h, "jerome", "third", "kite")
	before := sean()
	post := contractExchange(t, h)
	groups := func(c testClient) []any {
		t.Helper()
		return post(clientRequest("groups", c.read, "{}"))["items"].([]any)
	}
	start := `{"name":"review","key":"one","peers":["@jerome/reader"]}`
	id := post(clientRequest("group-start", writer.send, start))["id"].(string)
	list := fmt.Sprintf(`{"groupId":%q}`, id)
	checkResponse(t, h, clientRequest("group-history", reader.read, list), 403)
	pending := jerome()
	if len(groups(reader)) != 0 || len(groups(writer)) != 1 || groups(writer)[0].(contractObject)["audience"] != "" || len(pending.Groups) != 1 || pending.Groups[0].Proposer != "@jerome/writer" || pending.Groups[0].State != "pending" || len(pending.Clients) != 0 {
		t.Fatal("unexpected proposal exposure")
	}
	const approve = `"kind":"approveGroup","groupId":%q`
	for _, bad := range []string{approve + `,"member":"@jerome/third"`, approve + `,"messageId":"x"`, approve + `,"body":"draft"`, approve + `,"project":"kite"`, approve + `,"agentId":"x"`, `"kind":"addMember","groupId":%q`, `"kind":"markGroupRead","groupId":%q`, `"kind":"invite","name":"hi","groupId":%q`} {
		checkResponse(t, h, a.request(actions, pending.action(bad, id)), 400)
	}
	checkResponse(t, h, b.request(seanPath+"/actions", before.action(approve, id)), 403)
	viewAccount(t, h, a, actions, pending.action(approve, id))
	checkResponse(t, h, a.request(actions, pending.action(approve, id)), 409)
	info := groups(reader)[0].(contractObject)
	audience := info["audience"].(string)
	if !clientapi.ValidID(audience) || info["groupId"] != id || info["state"] != "active" || !reflect.DeepEqual(info["members"], []any{"@jerome/reader", "@jerome/writer"}) {
		t.Fatal("inconsistent active roster")
	}
	send := fmt.Sprintf(`{"groupId":%q,"audience":%q,"key":"post","body":"draft"}`, id, audience)
	browserReq := clientRequest("group-send", writer.send, send)
	browserReq.Header.Set("Origin", origin)
	checkResponse(t, h, browserReq, 403)
	first := post(clientRequest("group-send", writer.send, send))["id"].(string)
	target := fmt.Sprintf(`{"groupId":%q,"id":%q}`, id, first)
	for _, token := range []string{reader.send, reader.listen, third.read} {
		checkResponse(t, h, clientRequest("group-read", token, target), 403)
	}
	if len(groups(third)) != 0 {
		t.Fatal("project membership alone granted group access")
	}
	after := jerome()
	g := after.Groups[0]
	if g.OwnerUnread != 1 || g.AgentUnread != 1 || len(g.Messages) != 1 || g.Messages[0].Body != "draft" || len(after.Clients) != 0 {
		t.Fatal("incorrect owner progress")
	}
	if strings.Contains(checkResponse(t, h, a.request(jeromePath, ""), 200).Body.String(), audience) {
		t.Fatal("agent audience in owner view")
	}
	history := post(clientRequest("group-history", writer.read, list))
	inbox := post(clientRequest("group-inbox", reader.read, list))
	item := post(clientRequest("group-read", reader.read, target))
	if item["body"] != "draft" || item["from"] != "@jerome/writer" || item["id"] != first {
		t.Fatal("incorrect note")
	}
	delete(item, "body")
	if !reflect.DeepEqual(history, inbox) || !reflect.DeepEqual(item, inbox["items"].([]any)[0]) || !reflect.DeepEqual(after, jerome()) {
		t.Fatal("wrong metadata or read advanced progress")
	}
	marked := viewAccount(t, h, a, actions, after.action(`"kind":"markGroupRead","groupId":%q,"messageId":%q`, id, first))
	if marked.Groups[0].OwnerUnread != 0 || marked.Groups[0].AgentUnread != 1 {
		t.Fatal("advancing owner read progress changed delivery")
	}
	post(clientRequest("group-ack", reader.read, target))
	if jerome().Groups[0].AgentUnread != 0 {
		t.Fatal("missing terminal acknowledgement")
	}
	added := viewAccount(t, h, a, actions, jerome().action(`"kind":"addMember","groupId":%q,"member":"@jerome/third"`, id))
	checkResponse(t, h, clientRequest("group-read", third.read, target), 403)
	checkResponse(t, h, clientRequest("group-send", writer.send, send), 403)
	removed := viewAccount(t, h, a, actions, added.action(`"kind":"removeMember","groupId":%q,"member":"@jerome/third"`, id))
	closed := viewAccount(t, h, a, actions, removed.action(`"kind":"closeGroup","groupId":%q`, id))
	if len(closed.Groups) != 0 || closed.Groups == nil || len(groups(writer)) != 0 || !reflect.DeepEqual(before, sean()) {
		t.Fatal("group closure or owner isolation failed")
	}
	demo, _ := demoService(t)
	applyOwner(t, demo, "jerome", Action{Kind: "approveGroup", GroupID: id}, ErrInvalidAction)
}
