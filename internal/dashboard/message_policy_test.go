package dashboard

import (
	"fmt"
	"testing"
)

func TestMessageTypeContract(t *testing.T) {
	h, codes := accountHandler(t)
	owner := ownerSession(t, h, "jerome", codes["jerome"])
	other := ownerSession(t, h, "sean", codes["sean"])
	a := approvedClient(t, h, "jerome", "sender")
	b := approvedClient(t, h, "jerome", "reader")
	thread := startContact(t, h, "jerome", a, "@jerome/reader", "opening")
	post := contractExchange(t, h)
	send := func(kind string) string {
		return fmt.Sprintf(`{"threadId":%q,"key":"ask","body":"Time?","type":%s}`, thread, kind)
	}
	for _, bad := range []string{`"task"`, `"approval"`, `"result"`, `"Question"`, `""`, "null", "1"} {
		checkResponse(t, h, clientRequest("send", a.send, send(bad)), 400)
	}
	id := post(clientRequest("send", a.send, send(`"question"`)))["id"]
	target := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, id)
	for route, key := range map[string]string{"read": b.read, "sent": a.read} {
		got := post(clientRequest(route, key, target))
		if got["type"] != "question" || got["kind"] != "note" || got["body"] != "Time?" {
			t.Fatal("incorrect typed delivery")
		}
	}
	v := viewAccount(t, h, owner, jeromePath, "")
	block := `"kind":"blockMessageType","threadId":%q,"type":"question"`
	checkResponse(t, h, other.request(seanPath+"/actions", viewAccount(t, h, other, seanPath, "").action(block, thread)), 403)
	checkResponse(t, h, owner.request(actions, v.action(block+`,"body":"extra"`, thread)), 400)
	viewAccount(t, h, owner, actions, v.action(block, thread))
	checkResponse(t, h, clientRequest("send", a.send, send(`"question"`)), 403)
	checkResponse(t, h, owner.request(actions, v.action(block, thread)), 409)
}
