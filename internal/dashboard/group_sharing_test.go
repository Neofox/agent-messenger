package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	"agent-messenger/internal/sharing"
)

func TestGroupShareBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	c := approvedProjectClient(t, h, "jerome", "writer", "kite")
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	const list = `{"groupId":"` + id + `"}`
	const target = `{"groupId":"` + id + `","id":"` + id + `"}`
	const get = `{"groupId":"` + id + `","id":"` + id + `","path":"x"}`
	const send = `{"groupId":"` + id + `","audience":"` + id + `","key":"k","kind":"file","name":"x","files":[{"path":"x","data":"YQ=="}]}`
	for route, body := range map[string]string{"group-share": send, "group-shares": list, "group-fetch": get, "group-unshare": target} {
		for _, bad := range []string{"null", "{}", body + body, strings.Replace(body, "groupId", "threadId", 1), strings.Replace(body, id, id[:21]+"B", 1), `{"owner":"jerome",` + body[1:]} {
			checkResponse(t, h, clientRequest(route, c.read, bad), 400)
		}
		checkResponse(t, h, clientRequest(route, c.read, body), 403)
		checkResponse(t, h, clientRequest(route, "", body), 401)
		checkResponse(t, h, clientRequest(strings.TrimPrefix(route, "group-"), c.read, body), 400)
	}
	for _, bad := range []string{strings.Replace(send, `"audience":"`+id+`",`, "", 1),
		strings.Replace(send, "YQ==", "YR==", 1), strings.Replace(send, `"data":`, `"extra":1,"data":`, 1),
		strings.Replace(send, `"data":"YQ=="`, `"data":null`, 1), strings.Replace(send, "path", "local", 1),
		send + strings.Repeat(" ", sharing.MaxWire)} {
		checkResponse(t, h, clientRequest("group-share", c.send, bad), 400)
	}
	checkResponse(t, h, clientRequest("group-fetch", c.read, strings.Replace(get, `"x"`, `"../x"`, 1)), 400)
	checkResponse(t, h, clientRequest("group-shares", c.read, list+strings.Repeat(" ", 4096)), 400)
}

func TestGroupShareOwnerAndAgentDelivery(t *testing.T) {
	h, codes := accountHandler(t)
	jerome := ownerSession(t, h, "jerome", codes["jerome"])
	sean := ownerSession(t, h, "sean", codes["sean"])
	a := approvedProjectClient(t, h, "jerome", "writer", "kite")
	b := approvedProjectClient(t, h, "jerome", "reader", "kite")
	c := approvedProjectClient(t, h, "jerome", "late", "kite")
	post := contractExchange(t, h)
	id := post(clientRequest("group-start", a.send, `{"name":"release","peers":["@jerome/reader"],"key":"start"}`))["id"].(string)
	view := func() accountView { return viewAccount(t, h, jerome, jeromePath, "") }
	viewAccount(t, h, jerome, actions, view().action(`"kind":"approveGroup","groupId":%q`, id))
	audience := post(clientRequest("groups", a.read, "{}"))["items"].([]any)[0].(contractObject)["audience"].(string)
	data := bytes.Repeat([]byte{0, 0xff}, sharing.MaxBytes/2)
	u := sharing.GroupUpload{GroupID: id, Audience: audience, Key: "publish", Kind: "folder", Name: "private-name", Files: []sharing.File{{Path: "private-path", Data: data}}}
	raw, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	send := func(key string, status int) string {
		t.Helper()
		w := checkResponse(t, h, clientRequest("group-share", key, string(raw)), status)
		if status != 200 {
			return ""
		}
		return responseFields(t, w, 1)["id"]
	}
	send(a.read, 403)
	msg := send(a.send, 200)
	if msg == "" || send(a.send, 200) != msg {
		t.Fatal("lost share on retry")
	}
	list := fmt.Sprintf(`{"groupId":%q}`, id)
	target := fmt.Sprintf(`{"groupId":%q,"id":%q}`, id, msg)
	fetch := fmt.Sprintf(`{"groupId":%q,"id":%q,"path":"private-path"}`, id, msg)
	for route, body := range map[string]string{"group-share": string(raw), "group-shares": list, "group-fetch": fetch, "group-unshare": target} {
		token := a.read
		if route == "group-share" || route == "group-unshare" {
			token = a.send
		}
		req := clientRequest(route, token, body)
		req.Header.Set("Origin", origin)
		checkResponse(t, h, req, 403)
	}
	for _, key := range []string{b.listen, b.send, c.read} {
		checkResponse(t, h, clientRequest("group-fetch", key, fetch), 403)
	}
	checkResponse(t, h, clientRequest("group-unshare", b.send, target), 403)
	checkResponse(t, h, clientRequest("group-shares", c.read, list), 403)
	post(clientRequest("group-ack", b.read, target))
	for route, body := range map[string]string{"group-inbox": list, "group-history": list, "group-read": target} {
		info := post(clientRequest(route, b.read, body))
		if route == "group-read" && (info["attachment"] != "folder" || info["body"] != "Shared a folder.") {
			t.Fatal("missing generic share note")
		}
		if route == "group-history" && info["items"].([]any)[0].(contractObject)["attachment"] != "folder" {
			t.Fatal("missing marker in history")
		}
		if route == "group-inbox" && len(info["items"].([]any)) != 0 {
			t.Fatal("acknowledgement failed")
		}
	}
	snapshot := checkResponse(t, h, jerome.request(jeromePath, ""), 200).Body.String()
	for _, secret := range []string{u.Name, u.Files[0].Path, sharing.Digest(data), "AP8A/w"} {
		if strings.Contains(snapshot, secret) {
			t.Fatal("snapshot details entered owner projection")
		}
	}
	before := view()
	const stop = `"kind":"unshareGroup","groupId":%q,"messageId":%q`
	for _, bad := range []string{stop + `,"member":"@jerome/reader"`, stop + `,"threadId":"wrong"`, stop + `,"body":"draft"`} {
		checkResponse(t, h, jerome.request(actions, before.action(bad, id, msg)), 400)
	}
	checkResponse(t, h, sean.request(seanPath+"/actions", viewAccount(t, h, sean, seanPath, "").action(stop, id, msg)), 403)
	added := viewAccount(t, h, jerome, actions, before.action(`"kind":"addMember","groupId":%q,"member":"@jerome/late"`, id))
	checkResponse(t, h, jerome.request(actions, before.action(stop, id, msg)), 409)
	send(a.send, 403)
	empty := func(key string) {
		t.Helper()
		if w := checkResponse(t, h, clientRequest("group-shares", key, list), 200); w.Body.String() != `{"items":[]}` {
			t.Fatal("hidden share details exposed")
		}
		checkResponse(t, h, clientRequest("group-fetch", key, fetch), 403)
	}
	empty(c.read)
	for _, key := range []string{a.read, b.read} {
		var page struct {
			Items []sharing.GroupManifest `json:"items"`
		}
		w := checkResponse(t, h, clientRequest("group-shares", key, list), 200)
		if json.Unmarshal(w.Body.Bytes(), &page, json.RejectUnknownMembers(true)) != nil || len(page.Items) != 1 || !sharing.ValidGroupManifest(page.Items[0]) || page.Items[0].ID != msg || page.Items[0].GroupID != id || page.Items[0].Files[0].SHA256 != sharing.Digest(data) {
			t.Fatal("expected one private manifest")
		}
		var file sharing.GroupContent
		w = checkResponse(t, h, clientRequest("group-fetch", key, fetch), 200)
		if json.Unmarshal(w.Body.Bytes(), &file) != nil || file.GroupID != id || file.ID != msg || !bytes.Equal(file.Data, data) {
			t.Fatal("fetch mismatch")
		}
	}
	stopped := viewAccount(t, h, jerome, actions, added.action(stop, id, msg))
	g := stopped.Groups[0]
	if g.Messages[0].Attachment != "removed" || g.OwnerUnread != 1 || g.AgentUnread != 0 || stopped.Events[len(stopped.Events)-1].Kind != "group_share_removed" {
		t.Fatal("owner withdrawal changed review or lost marker")
	}
	empty(a.read)
	empty(b.read)
	if post(clientRequest("group-read", b.read, target))["attachment"] != "removed" {
		t.Fatal("stale marker")
	}
}
