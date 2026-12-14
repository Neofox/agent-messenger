package dashboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"agent-messenger/internal/sharing"
)

func TestHistoryBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	a := approvedClient(t, h, "jerome", "writer")
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	const list = `{"threadId":"` + id + `"}`
	const sent = `{"threadId":"` + id + `","id":"` + id + `"}`
	for route, body := range map[string]string{"history": list, "sent": sent} {
		for _, bad := range []string{"null", "{}", body + body, body + strings.Repeat(" ", 4096),
			strings.Replace(body, id, "broken", 1),
			strings.Replace(body, `"threadId":`, `"threadId":null,"threadId":`, 1),
			strings.Replace(body, `"threadId":`, `"to":"@sean/muse","threadId":`, 1),
		} {
			checkResponse(t, h, clientRequest(route, a.read, bad), 400)
		}
		checkResponse(t, h, clientRequest(route, "", body), 401)
		checkResponse(t, h, clientRequest(route, a.read, body), 403)
	}
	for _, before := range []string{`""`, "null", "0", `"not-an-id"`, `"AAAAAAAAAAAAAAAAAAAAAB"`} {
		checkResponse(t, h, clientRequest("history", a.read, fmt.Sprintf(`{"threadId":%q,"before":%s}`, id, before)), 400)
	}
	checkResponse(t, h, clientRequest("sent", a.read, list), 400)
	checkResponse(t, h, clientRequest("history", a.read, sent), 400)
}

func TestHistoryContract(t *testing.T) {
	h, codes := accountHandler(t)
	sean := ownerSession(t, h, "sean", codes["sean"])
	ctx, s := t.Context(), h.service
	a := approvedClient(t, h, "jerome", "writer")
	b := approvedClient(t, h, "sean", "reader")
	other := approvedClient(t, h, "jerome", "extra")
	thread := startContact(t, h, "jerome", a, "@sean/reader", "open")
	request := fmt.Sprintf(`{"threadId":%q}`, thread)
	checkResponse(t, h, clientRequest("history", a.read, request), 403)
	checkResponse(t, h, clientRequest("history", b.read, request), 403)
	if err := s.registry.DecidePair(ctx, s.tokens["sean"], thread, "accept"); err != nil {
		t.Fatal(err)
	}
	post := contractExchange(t, h)
	history := func(token string) contractObject {
		t.Helper()
		return post(clientRequest("history", token, request))
	}
	start := history(a.read)["items"].([]any)[0].(contractObject)
	first := start["id"].(string)
	if start["kind"] != "request" || start["from"] != "@jerome/writer" || start["to"] != "@sean/reader" || start["threadId"] != thread || start["replyTo"] != "" {
		t.Fatal("incorrect opening metadata")
	}
	reply, err := s.registry.SendDirect(ctx, b.send, thread, "reply", "private text", first)
	if err != nil {
		t.Fatal(err)
	}
	target := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, reply)
	// Both calls are otherwise valid. An unknown target would also return
	// 403 and could hide a missing browser-origin check.
	for route, body := range map[string]string{"history": request, "sent": target} {
		req := clientRequest(route, b.read, body)
		req.Header.Set("Origin", origin)
		checkResponse(t, h, req, 403)
	}
	for _, token := range []string{a.send, b.send, b.listen, other.read} {
		checkResponse(t, h, clientRequest("history", token, request), 403)
		checkResponse(t, h, clientRequest("sent", token, target), 403)
	}
	checkResponse(t, h, clientRequest("sent", a.read, target), 403)
	checkResponse(t, h, clientRequest("read", b.read, target), 403)
	checkResponse(t, h, clientRequest("ack", b.read, target), 403)
	post(clientRequest("ack", a.read, target))
	share, err := s.registry.Share(ctx, a.send, sharing.Upload{ThreadID: thread, Key: "share", Kind: "file", Name: "secret", Files: []sharing.File{{Path: "secret", Data: []byte("fixture")}}})
	if err != nil {
		t.Fatal(err)
	}
	beforeOwner := checkResponse(t, h, sean.request(seanPath, ""), 200).Body.String()
	beforeInbox := post(clientRequest("inbox", b.read, "{}"))
	page := history(b.read)
	items := page["items"].([]any)
	if len(items) != 3 || !reflect.DeepEqual(page, history(a.read)) || !reflect.DeepEqual(items[2], start) || items[0].(contractObject)["attachment"] != "file" {
		t.Fatal("expected one shared timeline with newest metadata first")
	}
	got := post(clientRequest("sent", b.read, target))
	if got["body"] != "private text" || got["replyTo"] != first || got["kind"] != "reply" || got["from"] != "@sean/reader" || got["to"] != "@jerome/writer" {
		t.Fatal("missing sent reply")
	}
	delete(got, "body")
	if !reflect.DeepEqual(got, items[1]) {
		t.Fatal("sent lookup disagrees with timeline")
	}
	if beforeOwner != checkResponse(t, h, sean.request(seanPath, ""), 200).Body.String() || !reflect.DeepEqual(beforeInbox, post(clientRequest("inbox", b.read, "{}"))) {
		t.Fatal("history changed progress")
	}
	if err := s.registry.Unshare(ctx, a.send, thread, share); err != nil {
		t.Fatal(err)
	}
	shareTarget := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, share)
	removed := post(clientRequest("sent", a.read, shareTarget))
	if removed["attachment"] != "removed" || removed["body"] != "Shared a file." || history(b.read)["items"].([]any)[0].(contractObject)["attachment"] != "removed" {
		t.Fatal("expected generic withdrawal")
	}
	if err := s.registry.DecidePair(ctx, s.tokens["sean"], thread, "disconnect"); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("history", a.read, request), 403)
	checkResponse(t, h, clientRequest("sent", b.read, target), 403)
}

func TestHistoryPageBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	a := approvedClient(t, h, "jerome", "writer")
	b := approvedClient(t, h, "jerome", "reader")
	thread := startContact(t, h, "jerome", a, "@jerome/reader", "open")
	post := contractExchange(t, h)
	list := func(before string) contractObject {
		t.Helper()
		req := fmt.Sprintf(`{"threadId":%q}`, thread)
		if before != "" {
			req = fmt.Sprintf(`{"threadId":%q,"before":%q}`, thread, before)
		}
		return post(clientRequest("history", b.read, req))
	}
	oldest := list("")["items"].([]any)[0].(contractObject)["id"].(string)
	var anchor string
	for i := range 25 {
		id, err := h.service.registry.SendDirect(t.Context(), a.send, thread, fmt.Sprint(i), "private", "")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			anchor = id
		}
	}
	first := list("")
	if len(first["items"].([]any)) != 25 || first["next"] != anchor || first["remaining"] != float64(1) {
		t.Fatal("invalid cursor")
	}
	post(clientRequest("ack", b.read, fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, anchor)))
	last := list(anchor)
	if len(last["items"].([]any)) != 1 || last["items"].([]any)[0].(contractObject)["id"] != oldest || last["remaining"] != float64(0) || last["next"] != nil {
		t.Fatal("lost oldest message")
	}
	if end := list(oldest); len(end["items"].([]any)) != 0 || end["remaining"] != float64(0) || end["next"] != nil {
		t.Fatal("cursor should end here")
	}
}
