package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const shortPolicy = `"kind":"setRetention","retention":{"messages":"7d","files":"1d"}`

func TestRetentionOwnerBoundary(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	before := viewAccount(t, h, a, jeromePath, "")
	update := before.action(shortPolicy)
	checkResponse(t, h, browser{}.request(actions, update), 401)
	checkResponse(t, h, b.request(actions, update), 403)
	for _, fields := range []string{
		`"kind":"setRetention"`,
		`"kind":"setRetention","retention":null`,
		`"kind":"setRetention","retention":{"messages":"1d"}`,
		`"kind":"setRetention","retention":{"messages":"0d","files":"7d"}`,
		`"kind":"setRetention","retention":{"messages":"1d","files":null}`,
		`"kind":"setRetention","retention":{"messages":"1d","files":"7d","extra":"no"}`,
		`"kind":"setRetention","retention":{"messages":"1d","files":"7d","files":"1d"}`,
		shortPolicy + `,"name":"extra"`, shortPolicy + `,"project":"kite"`,
		shortPolicy + `,"messageId":"extra"`, shortPolicy + `,"groupId":"extra"`,
		`"kind":"invite","name":"extra","retention":null`,
		`"kind":"invite","name":"extra","retention":{}`,
		`"kind":"invite","name":"extra","retention":{"messages":"1d","files":"1d"}`,
	} {
		checkResponse(t, h, a.request(actions, before.action("%s", fields)), 400)
	}
	checkPolicy := func(user browser, path, body, messages, files string) {
		t.Helper()
		w := checkResponse(t, h, user.request(path, body), 200)
		var data struct{ Retention map[string]string }
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Retention) != 2 || data.Retention["messages"] != messages || data.Retention["files"] != files {
			t.Fatal("wrong retention projection")
		}
	}
	checkPolicy(a, jeromePath, "", "30d", "7d")
	checkPolicy(a, actions, update, "7d", "1d")
	checkResponse(t, h, a.request(actions, update), 409)
	current := viewAccount(t, h, a, jeromePath, "")
	event := current.Events[len(current.Events)-1]
	if current.Version != before.Version+1 || event.Kind != "retention_changed" || event.AgentID != "" || event.Name != "" || event.Scope != "" {
		t.Fatal("wrong policy event")
	}
	checkResponse(t, h, a.request(actions, current.action(shortPolicy)), 403)
	checkPolicy(a, actions, current.action(`"kind":"setRetention","retention":{"messages":"forever","files":"90d"}`), "forever", "90d")
	checkPolicy(b, seanPath, "", "30d", "7d")
	demo := startDemo(t)
	if strings.Contains(string(exchange(t, request(t, demo, "GET", jeromePath, ""), 200)), `"retention"`) {
		t.Fatal("demo exposes retention")
	}
	exchange(t, request(t, demo, "POST", actions, update), 400)
}

func TestRetentionExpiryInvalidatesPendingDecision(t *testing.T) {
	h, codes, path := accountFixture(t)
	owner := ownerSession(t, h, "jerome", codes["jerome"])
	a := approvedProjectClient(t, h, "jerome", "writer", "kite")
	approvedProjectClient(t, h, "jerome", "reader", "kite")
	post := contractExchange(t, h)
	id := post(clientRequest("group-start", a.send, `{"name":"review","peers":["@jerome/reader"],"key":"start"}`))["id"].(string)
	view := func() accountView { return viewAccount(t, h, owner, jeromePath, "") }
	viewAccount(t, h, owner, actions, view().action(`"kind":"approveGroup","groupId":%q`, id))
	audience := post(clientRequest("groups", a.read, "{}"))["items"].([]any)[0].(contractObject)["audience"].(string)
	note := post(clientRequest("group-send", a.send, fmt.Sprintf(`{"groupId":%q,"audience":%q,"key":"test","body":"old text"}`, id, audience)))["id"].(string)
	previous := view()
	if strings.Contains(checkResponse(t, h, owner.request(jeromePath, ""), 200).Body.String(), `"expired"`) {
		t.Fatal("live messages must omit the expired flag")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE group_messages SET at_ns=? WHERE id=?", time.Now().Add(-31*24*time.Hour).UnixNano(), note); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, owner.request(actions, previous.action(shortPolicy)), 409)
	w := checkResponse(t, h, owner.request(jeromePath, ""), 200)
	if strings.Contains(w.Body.String(), "old text") || !strings.Contains(w.Body.String(), `"expired":true`) || !strings.Contains(w.Body.String(), `"messages":"30d"`) {
		t.Fatal("stale or incomplete expiry view")
	}
	now := view()
	if now.Version != previous.Version+1 || now.Events[len(now.Events)-1].Kind != "content_expired" || now.Groups[0].OwnerUnread != 0 || now.Groups[0].AgentUnread != 0 || now.Groups[0].Messages[0].ID != note {
		t.Fatal("stale counts or duplicate event")
	}
}

func TestRetentionIdleSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, path := accountFixture(t)
		writer := approvedProjectClient(t, h, "jerome", "writer", "kite")
		approvedProjectClient(t, h, "jerome", "reader", "kite")
		if _, err := h.service.registry.ClientStart(t.Context(), writer.send, "@jerome/reader", "pending", "private draft"); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		// Put the deadline just beyond the first idle check. No request
		// may touch the owner or agent API between here and inspection.
		sent := time.Now().Add(-30*24*time.Hour + time.Minute + time.Second)
		if _, err := db.Exec("UPDATE direct_messages SET at_ns=?", sent.UnixNano()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.service.maintainRetention(ctx)
		}()
		synctest.Wait()
		for _, want := range []string{"private draft", ""} {
			time.Sleep(time.Minute)
			synctest.Wait()
			var body string
			if err := db.QueryRow("SELECT body FROM direct_messages").Scan(&body); err != nil || body != want {
				t.Fatal("idle expiry ran at the wrong time", err)
			}
		}
		cancel()
		<-done
	})
}
