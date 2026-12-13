package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	"agent-messenger/internal/sharing"
)

func TestShareBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	c := approvedClient(t, h, "alex", "writer")
	const thread = "AAAAAAAAAAAAAAAAAAAAAA"
	const valid = `{"threadId":"AAAAAAAAAAAAAAAAAAAAAA","key":"k","kind":"file","name":"x","files":[{"path":"x","data":"YQ=="}]}`
	for _, body := range []string{
		"null", "{}", valid + "{}", valid + strings.Repeat(" ", sharing.MaxWire),
		strings.Replace(valid, "YQ==", "YR==", 1), strings.Replace(valid, "YQ==", "bad", 1),
		strings.Replace(valid, `"data":"YQ=="`, `"data":null`, 1),
		strings.Replace(valid, `"data":`, `"type":"file","data":`, 1),
		strings.Replace(valid, `"data":`, `"data":"","data":`, 1),
		strings.Replace(valid, `"key":`, `"owner":"alex","key":`, 1),
		strings.Replace(valid, `"path":"x"`, `"path":"../x"`, 1),
		strings.Replace(valid, thread, "wrong", 1),
	} {
		checkResponse(t, h, clientRequest("share", c.send, body), 400)
	}
	r := clientRequest("share", c.send, valid)
	r.Header.Set("Origin", origin)
	checkResponse(t, h, r, 403)
	checkResponse(t, h, clientRequest("share", c.send, valid), 403)
	checkResponse(t, h, clientRequest("shares", c.read, `{"threadId":"`+thread+`","after":"x"}`), 400)
	checkResponse(t, h, clientRequest("fetch", c.read, `{"threadId":"`+thread+`","id":"`+thread+`","path":"../x"}`), 400)
	for _, route := range []string{"share", "shares", "fetch", "unshare"} {
		checkResponse(t, h, clientRequest(route, "", "{}"), 401)
		checkResponse(t, h, clientRequest(route, c.read, "null"), 400)
	}
}

func TestShareDelivery(t *testing.T) {
	h, codes := accountHandler(t)
	alex := ownerSession(t, h, "alex", codes["alex"])
	sam := ownerSession(t, h, "sam", codes["sam"])
	a := approvedClient(t, h, "alex", "writer")
	b := approvedClient(t, h, "sam", "reader")
	other := approvedClient(t, h, "alex", "other")
	thread := startContact(t, h, "alex", a, "@sam/reader", "start")
	data := bytes.Repeat([]byte{128, 0, 1, 2}, sharing.MaxBytes/4)
	u := sharing.Upload{ThreadID: thread, Key: "put", Name: "private-bundle", Kind: "folder", Files: []sharing.File{
		{Path: "docs/private.bin", Data: data}, {Path: "empty", Data: []byte{}},
	}}
	body, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("share", a.send, string(body)), 403)
	if err := h.service.registry.DecidePair(t.Context(), h.service.tokens["sam"], thread, "accept"); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("share", a.read, string(body)), 403)
	id := responseFields(t, checkResponse(t, h, clientRequest("share", a.send, string(body)), 200), 1)["id"]
	if id == "" || responseFields(t, checkResponse(t, h, clientRequest("share", a.send, string(body)), 200), 1)["id"] != id {
		t.Fatal("retry mismatch")
	}
	target := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, id)
	get := fmt.Sprintf(`{"threadId":%q,"id":%q,"path":"docs/private.bin"}`, thread, id)
	list := fmt.Sprintf(`{"threadId":%q}`, thread)
	checkResponse(t, h, clientRequest("shares", other.read, list), 403)
	for _, key := range []string{other.read, a.send, b.listen, b.send} {
		checkResponse(t, h, clientRequest("fetch", key, get), 403)
	}
	for _, key := range []string{a.read, b.read} {
		w := checkResponse(t, h, clientRequest("shares", key, list), 200)
		var page struct {
			Items []sharing.Manifest `json:"items"`
		}
		if json.Unmarshal(w.Body.Bytes(), &page, json.RejectUnknownMembers(true)) != nil || len(page.Items) != 1 || !sharing.ValidManifest(page.Items[0]) || page.Items[0].From != "@alex/writer" || page.Items[0].ID != id || page.Items[0].Files[0].SHA256 != sharing.Digest(data) {
			t.Fatal("expected manifest only")
		}
	}
	for _, raw := range []string{
		checkResponse(t, h, clientRequest("inbox", b.read, "{}"), 200).Body.String(),
		checkResponse(t, h, clientRequest("read", b.read, target), 200).Body.String(),
		checkResponse(t, h, alex.request(alexPath, ""), 200).Body.String(),
		checkResponse(t, h, sam.request(samPath, ""), 200).Body.String(),
	} {
		if !strings.Contains(raw, `"attachment":"folder"`) || strings.Contains(raw, "private-") || strings.Contains(raw, "private.bin") || strings.Contains(raw, `"data":`) || len(raw) > 20000 {
			t.Fatal("unsafe attachment projection")
		}
	}
	checkResponse(t, h, clientRequest("ack", b.read, target), 200)
	checkResponse(t, h, clientRequest("fetch", a.read, get), 200)
	w := checkResponse(t, h, clientRequest("fetch", b.read, get), 200)
	var got sharing.Content
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ThreadID != thread || got.ID != id || got.Path != "docs/private.bin" || !bytes.Equal(got.Data, data) {
		t.Fatal("incorrect file")
	}
	checkResponse(t, h, clientRequest("unshare", b.send, target), 403)
	fields := `"kind":"unshare","threadId":%q,"messageId":%q`
	forbidden := viewAccount(t, h, sam, samPath, "").action(fields, thread, id)
	checkResponse(t, h, sam.request(samPath+"/actions", forbidden), 403)
	owner := viewAccount(t, h, alex, alexPath, "")
	action := owner.action(fields, thread, id)
	checkResponse(t, h, alex.request(actions, owner.action(fields+`,"project":"household"`, thread, id)), 400)
	checkResponse(t, h, alex.request(actions, action), 200)
	checkResponse(t, h, alex.request(actions, action), 409)
	checkResponse(t, h, clientRequest("unshare", a.send, target), 200)
	checkResponse(t, h, clientRequest("fetch", b.read, get), 403)
	checkResponse(t, h, clientRequest("share", a.send, string(body)), 403)
	if w := checkResponse(t, h, clientRequest("read", b.read, target), 200); !strings.Contains(w.Body.String(), `"attachment":"removed"`) {
		t.Fatal("missing removal status")
	}
	if w := checkResponse(t, h, clientRequest("shares", b.read, list), 200); w.Body.String() != `{"items":[]}` {
		t.Fatal("withdrawn metadata still visible")
	}
}
