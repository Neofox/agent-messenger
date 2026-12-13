package dashboard

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"
)

const approvalsPath = alexPath + "/approvals"

func TestOwnerApprovalAssets(t *testing.T) {
	demo := startDemo(t)
	h, _ := accountHandler(t)
	for path, content := range map[string]string{
		"/approvals":          "text/html",
		"/approvals/page.css": "text/css",
		"/approvals/page.js":  "text/javascript",
	} {
		exchange(t, request(t, demo, "GET", path, ""), 404)
		w := checkResponse(t, h, browser{}.request(path, ""), 200)
		if !strings.HasPrefix(w.Header().Get("Content-Type"), content) || w.Header().Get("Content-Security-Policy") != policy || w.Body.Len() == 0 {
			t.Fatalf("unprotected or missing asset %s", path)
		}
		checkResponse(t, h, browser{}.request(path, "{}"), 405)
	}
	exchange(t, request(t, demo, "GET", approvalsPath, ""), 404)
	exchange(t, request(t, demo, "POST", approvalsPath, "{}"), 404)
	for _, path := range []string{"/approvals?x", "/approvals/", "/approvals/../page.js", approvalsPath + "?x", approvalsPath + "/"} {
		checkResponse(t, h, browser{}.request(path, ""), 404)
	}
}

func TestOwnerApprovalBoundary(t *testing.T) {
	h, codes := accountHandler(t)
	alex := ownerSession(t, h, "alex", codes["alex"])
	sam := ownerSession(t, h, "sam", codes["sam"])
	const id = "AAAAAAAAAAAAAAAAAAAAAA"
	const decision = `{"version":1,"threadId":"` + id + `","taskId":"` + id + `","decision":"approve"}`
	for _, body := range []string{"", decision} {
		for _, bad := range []browser{{}, {id: alex.id}, {cookie: alex.cookie}, {id: alex.id, cookie: sam.cookie}} {
			checkResponse(t, h, bad.request(approvalsPath, body), 401)
		}
		checkResponse(t, h, sam.request(approvalsPath, body), 403)
		for _, name := range []string{"Authorization", "X-Agent-Client", "Origin"} {
			r := alex.request(approvalsPath, body)
			r.Header.Set(name, "http://localhost:9124")
			checkResponse(t, h, r, 403)
		}
		r := alex.request(approvalsPath, body)
		r.Header.Add("X-Owner-Session", alex.id)
		checkResponse(t, h, r, 401)
	}
	r := alex.request(approvalsPath, decision)
	r.Header.Del("Origin")
	checkResponse(t, h, r, 403)
	r = alex.request(approvalsPath, "")
	r.Method = http.MethodDelete
	checkResponse(t, h, r, 405)
	for _, invalid := range []string{
		"null", "{}", decision + decision,
		strings.Replace(decision, id, "short", 1), strings.Replace(decision, "approve", "execute", 1),
		strings.Replace(decision, "decision", "Decision", 1), strings.Replace(decision, "1", "null", 1),
		`{"venue":"juniper",` + decision[1:], `{"version":1,` + decision[1:],
	} {
		checkResponse(t, h, alex.request(approvalsPath, invalid), 400)
	}
	checkResponse(t, h, alex.request(actions, decision), 400)
	r = alex.request(approvalsPath, decision)
	r.Body = &onFirstRead{ReadCloser: r.Body, run: func() {
		checkResponse(t, h, alex.request(logoutPath, "{}"), 200)
	}}
	checkResponse(t, h, r, 401)
}

func TestOwnerApprovalDecisions(t *testing.T) {
	for _, outcome := range []string{"withdrawn", "refused"} {
		t.Run(outcome, func(t *testing.T) {
			h, codes := accountHandler(t)
			alex := ownerSession(t, h, "alex", codes["alex"])
			sam := ownerSession(t, h, "sam", codes["sam"])
			nova := approvedProjectClient(t, h, "alex", "nova", "kite")
			iris := approvedProjectClient(t, h, "alex", "iris", "kite")
			thread := startContact(t, h, "alex", nova, "@alex/iris", "intro")
			s := h.service
			if err := s.registry.SetDelegation(t.Context(), s.tokens["alex"], thread, true); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			deadline := now.Add(time.Hour).Format(time.RFC3339)
			slot := now.Add(2 * time.Hour).Truncate(time.Minute).Format(time.RFC3339)
			task, err := s.registry.RequestApproval(t.Context(), nova.send, thread, "ask", "juniper", slot, deadline)
			if err != nil {
				t.Fatal(err)
			}
			proposal := map[string]string{
				"threadId": thread, "taskId": task, "from": "@alex/nova", "executor": "@alex/iris",
				"project": "kite", "venue": "juniper", "slot": slot, "deadline": deadline,
			}
			queue := func(b browser, owner, body, status string) int64 {
				t.Helper()
				w := checkResponse(t, h, b.request("/api/owners/"+owner+"/approvals", body), 200)
				var view struct {
					Owner     string              `json:"owner"`
					Version   int64               `json:"version"`
					Approvals []map[string]string `json:"approvals"`
				}
				if json.Unmarshal(w.Body.Bytes(), &view, json.RejectUnknownMembers(true)) != nil ||
					view.Owner != owner || view.Version < 1 || view.Approvals == nil {
					t.Fatal("invalid owner queue")
				}
				proposal["status"] = status
				if status == "" && len(view.Approvals) != 0 || status != "" && (len(view.Approvals) != 1 || !maps.Equal(view.Approvals[0], proposal)) {
					t.Fatalf("unexpected queue for %s, wanted %q", owner, status)
				}
				return view.Version
			}
			decision := func(version int64, action string) string {
				return fmt.Sprintf(`{"version":%d,"threadId":%q,"taskId":%q,"decision":%q}`, version, thread, task, action)
			}
			before := queue(alex, "alex", "", "")
			checkResponse(t, h, alex.request(approvalsPath, decision(before, "approve")), 403)
			if _, err := s.registry.UpdateTask(t.Context(), iris.send, thread, task, "review", "accept", ""); err != nil {
				t.Fatal(err)
			}
			checkResponse(t, h, alex.request(approvalsPath, decision(before, "approve")), 409)
			other := queue(sam, "sam", "", "")
			checkResponse(t, h, sam.request(samPath+"/approvals", decision(other, "approve")), 403)
			snapshot := viewAccount(t, h, alex, alexPath, "")
			version := queue(alex, "alex", "", "pending")
			if version != snapshot.Version {
				t.Fatal("dashboard and approvals disagree on audit version")
			}
			checkResponse(t, h, alex.request(approvalsPath, decision(version, "withdraw")), 403)
			action := "refuse"
			if outcome == "withdrawn" {
				version = queue(alex, "alex", decision(version, "approve"), "approved")
				checkResponse(t, h, alex.request(approvalsPath, decision(version, "refuse")), 403)
				action = "withdraw"
			}
			last := decision(version, action)
			after := queue(alex, "alex", last, outcome)
			checkResponse(t, h, alex.request(approvalsPath, last), 409)
			checkResponse(t, h, alex.request(actions, snapshot.action(`"kind":"invite","name":"late"`)), 409)
			if after != version+1 || queue(alex, "alex", "", outcome) != after {
				t.Fatal("stale decision changed the queue")
			}
			fresh := viewAccount(t, h, alex, alexPath, "")
			if fresh.Version != after || len(fresh.Events) != len(snapshot.Events) ||
				fresh.Clients[0].Delegation.Items[0].State != "stopped" {
				t.Fatal("dashboard must retain the audit version and omit unsupported decision events")
			}
			viewAccount(t, h, alex, actions, fresh.action(`"kind":"invite","name":"next"`))
		})
	}
}
