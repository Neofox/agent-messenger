package dashboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTaskInboxBoundary(t *testing.T) {
	h, _ := accountHandler(t)
	c := approvedProjectClient(t, h, "jerome", "reader", "kite")
	for _, key := range []string{"", "invalid"} {
		checkResponse(t, h, clientRequest("task-inbox", key, "{}"), 401)
	}
	for _, key := range []string{c.send, c.listen, h.service.tokens["jerome"], clientFixture().read} {
		checkResponse(t, h, clientRequest("task-inbox", key, "{}"), 403)
	}
	r := clientRequest("task-inbox", c.read, "{}")
	r.Header.Set("Origin", origin)
	checkResponse(t, h, r, 403)
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	for _, body := range []string{
		"null", "[]", "{}{}", "{}" + strings.Repeat(" ", 4095),
		`{"after":""}`, `{"after":null}`, `{"after":1}`, `{"after":"short"}`, `{"after":"AAAAAAAAAAAAAAAAAAAAAB"}`,
		`{"After":"` + id + `"}`, `{"after":"` + id + `","after":"` + id + `"}`,
		`{"view":"all"}`, `{"threadId":"` + id + `"}`, `{"before":"` + id + `"}`,
	} {
		checkResponse(t, h, clientRequest("task-inbox", c.read, body), 400)
	}
	checkResponse(t, h, clientRequest("task-inbox", c.read, `{"after":"`+id+`"}`), 403)
	post := contractExchange(t, h)
	if !reflect.DeepEqual(post(clientRequest("task-inbox", c.read, "{}")), contractObject{"items": []any{}, "remaining": float64(0)}) {
		t.Fatal("expected empty task inbox without a continuation")
	}
}

func TestTaskInboxPages(t *testing.T) {
	h, _ := accountHandler(t)
	ctx, s := t.Context(), h.service
	writer := approvedProjectClient(t, h, "jerome", "writer", "kite")
	reader := approvedProjectClient(t, h, "jerome", "reader", "kite")
	other := approvedProjectClient(t, h, "jerome", "other", "kite")
	peers := []string{"@jerome/reader", "@jerome/other"}
	var threads []string
	for i, peer := range peers {
		thread := startContact(t, h, "jerome", writer, peer, fmt.Sprintf("open%d", i))
		if err := s.registry.SetDelegation(ctx, s.tokens["jerome"], thread, true); err != nil {
			t.Fatal(err)
		}
		threads = append(threads, thread)
	}
	// Interleave requests from both contacts in deadline order.
	var want []any
	due := time.Now().UTC().Add(time.Hour)
	for i := range 26 {
		thread := threads[i%2]
		deadline := due.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		id, err := s.registry.RequestTask(ctx, writer.send, thread, fmt.Sprint(i), deadline, "private request")
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, contractObject{
			"threadId": thread, "id": id, "from": "@jerome/writer", "nextActor": peers[i%2],
			"nextAction": "decide", "state": "requested", "deadline": deadline, "latest": id,
		})
	}
	anchor := want[24].(contractObject)
	id := anchor["id"].(string)
	latest, err := s.registry.UpdateTask(ctx, reader.send, threads[0], id, "yes", "accept", "")
	if err != nil {
		t.Fatal(err)
	}
	anchor["state"], anchor["nextAction"], anchor["latest"] = "accepted", "report", latest
	post := contractExchange(t, h)
	counts := post(clientRequest("counts", writer.read, "{}"))
	first := post(clientRequest("task-inbox", writer.read, "{}"))
	if !reflect.DeepEqual(first, contractObject{"items": want[:25], "remaining": float64(1), "next": id}) {
		t.Fatal("expected only open task metadata with the last request ID as continuation")
	}
	if !reflect.DeepEqual(counts, post(clientRequest("counts", writer.read, "{}"))) {
		t.Fatal("listing work changed mail counts")
	}
	after := fmt.Sprintf(`{"after":%q}`, id)
	checkResponse(t, h, clientRequest("task-inbox", other.read, after), 403)
	checkResponse(t, h, clientRequest("task-inbox", writer.read, fmt.Sprintf(`{"after":%q}`, latest)), 403)
	if _, err := s.registry.UpdateTask(ctx, reader.send, threads[0], id, "done", "complete", "private result"); err != nil {
		t.Fatal(err)
	}
	last := post(clientRequest("task-inbox", writer.read, after))
	if !reflect.DeepEqual(last, contractObject{"items": want[25:], "remaining": float64(0)}) {
		t.Fatal("lost later work after completing the cursor task")
	}
	if err := s.registry.SetDelegation(ctx, s.tokens["jerome"], threads[0], false); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("task-inbox", writer.read, after), 403)
}
