//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	taskDeadline     = "2026-12-14T00:00:00Z"
	taskRequestJSON  = `{"threadId":"` + threadID + `","key":"-ask","deadline":"` + taskDeadline + `","body":"  check  "}`
	taskUpdateFields = `"threadId":"` + threadID + `","taskId":"` + messageID + `","key":"-answer"`
	taskAcceptJSON   = `{` + taskUpdateFields + `,"action":"accept"}`
	taskCompleteJSON = `{` + taskUpdateFields + `,"action":"complete","result":"  done  "}`
	taskReceiptJSON  = `{"id":"` + historyOutgoingID + `"}`
	taskItemJSON     = `{"id":"` + messageID + `","from":"@alex/muse","deadline":"` + taskDeadline + `","state":"requested","latest":"` + messageID + `"}`
)

func TestTaskCLIArguments(t *testing.T) {
	for _, args := range [][]string{{"task-inbox"}, {"task-inbox", messageID}} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != nil {
			t.Error("valid task inbox query rejected")
		}
	}
	for _, action := range []string{"accept", "decline", "cancel", "complete", "fail"} {
		if _, err := parse([]string{"-profile", "a", "task-update", threadID, messageID, "-k", action}); err != nil {
			t.Errorf("valid %s rejected", action)
		}
	}
	for _, args := range [][]string{
		{"tasks"}, {"tasks", threadID + "="}, {"tasks", threadID, messageID},
		{"task-inbox", ""}, {"task-inbox", "all"}, {"task-inbox", messageID[:21] + "B"},
		{"task-inbox", "requests", messageID}, {"task-inbox", messageID, threadID},
		{"task-request", threadID, "-k"}, {"task-request", threadID, "-k", taskDeadline, "text"},
		{"task-request", threadID, "bad key", taskDeadline}, {"task-request", threadID, "-k", "2026-12-14T00:00:00.0Z"},
		{"task-update", threadID, messageID, "-k"}, {"task-update", threadID, messageID, "-k", "accept", "text"},
		{"task-update", threadID, messageID + "=", "-k", "accept"}, {"task-update", threadID, messageID, "", "fail"},
		{"task-update", threadID, messageID, "-k", "stop"},
	} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != errInput {
			t.Errorf("accepted malformed %s", args[0])
		}
	}
}

func TestTaskArgumentsRejectedBeforeContact(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	for i, tc := range []struct{ name, args string }{
		{"tasks", "{}"}, {"tasks", targetJSON}, {"tasks", strings.Replace(historyTarget, threadID, threadID+"=", 1)},
		{"task-inbox", "null"}, {"task-inbox", "[]"}, {"task-inbox", historyTarget},
		{"task-inbox", `{"after":null}`}, {"task-inbox", `{"after":""}`}, {"task-inbox", `{"after":1}`},
		{"task-inbox", `{"after":"` + messageID[:21] + `B"}`}, {"task-inbox", `{"After":"` + messageID + `"}`},
		{"task-inbox", `{"after":"` + messageID + `","after":"` + threadID + `"}`},
		{"task-inbox", `{"view":"all"}`}, {"task-inbox", `{"after":"` + messageID + `","view":"notes"}`},
		{"task-inbox", `{"after":"` + messageID + `","limit":"1"}`},
		{"task-request", sendJSON},
		{"task-request", strings.Replace(taskRequestJSON, "-ask", "bad key", 1)},
		{"task-request", strings.Replace(taskRequestJSON, taskDeadline, "2026-12-14T00:00:00+00:00", 1)},
		{"task-request", strings.Replace(taskRequestJSON, taskDeadline, "2026-12-14T00:00:00.0Z", 1)},
		{"task-request", strings.Replace(taskRequestJSON, taskDeadline, "2026-02-29T00:00:00Z", 1)},
		{"task-request", strings.Replace(taskRequestJSON, "check", strings.Repeat("가", 171), 1)},
		{"task-request", strings.Replace(taskRequestJSON, "check", "", 1)},
		{"task-request", strings.Replace(taskRequestJSON, "}", `,"enabled":"true"}`, 1)},
		{"task-update", strings.Replace(taskAcceptJSON, "taskId", "id", 1)},
		{"task-update", strings.Replace(taskAcceptJSON, "-answer", "", 1)},
		{"task-update", strings.Replace(taskAcceptJSON, messageID, messageID[:21]+"B", 1)},
		{"task-update", strings.Replace(taskAcceptJSON, "accept", "approve", 1)},
		{"task-update", strings.Replace(taskAcceptJSON, "accept", "complete", 1)},
		{"task-update", strings.Replace(taskAcceptJSON, "accept", "fail", 1)},
		{"task-update", strings.Replace(taskAcceptJSON, "}", `,"result":null}`, 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "complete", "accept", 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "complete", "decline", 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "complete", "cancel", 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "done", "", 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "done", strings.Repeat("가", 171), 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "result", "body", 1)},
		{"task-update", strings.Replace(taskCompleteJSON, "}", `,"action":"fail"}`, 1)},
	} {
		if out, err := s.Call(t.Context(), tc.name, []byte(tc.args)); out != nil || err != errInput {
			t.Errorf("%s case %d did not fail locally", tc.name, i)
		}
	}
}

func TestTasksValidateMetadata(t *testing.T) {
	const page = `{"enabled":true,"items":[` + taskItemJSON + `]}`
	many := make([]string, 80)
	for i := range many {
		many[i] = strings.ReplaceAll(taskItemJSON, messageID, fmt.Sprintf("%021dA", i))
	}
	changed := strings.Replace(page, `"latest":"`+messageID, `"latest":"`+historyOutgoingID, 1)
	accepted := strings.Replace(changed, "requested", "accepted", 1)
	other := strings.ReplaceAll(taskItemJSON, messageID, historyOutgoingID)
	approval := func(state, status string) string {
		base := changed
		if state == "requested" {
			base = page
		}
		return strings.Replace(base, `"state":"requested"`, `"state":"`+state+`","approval":"`+status+`"`, 1)
	}
	for _, tc := range []struct {
		name, response string
		ok             bool
	}{
		{"requested", page, true},
		{"long conversation", strings.Replace(page, taskItemJSON, strings.Join(many, ","), 1), true},
		{"review", approval("requested", "review"), true},
		{"pending", approval("accepted", "pending"), true},
		{"approved", approval("accepted", "approved"), true},
		{"refused", approval("stopped", "refused"), true},
		{"withdrawn", approval("stopped", "withdrawn"), true},
		{"used", approval("completed", "used"), true},
		{"stopped", approval("stopped", "closed"), true},
		{"declined proposal", approval("declined", "closed"), true},
		{"cancelled proposal", approval("cancelled", "closed"), true},
		{"expired proposal", approval("expired", "closed"), true},
		{"null approval", strings.Replace(page, "}]", `,"approval":null}]`, 1), false},
		{"empty approval", approval("requested", ""), false},
		{"unknown approval", approval("accepted", "other"), false},
		{"unreviewed", approval("requested", "approved"), false},
		{"already reviewed", approval("accepted", "review"), false},
		{"still pending", approval("completed", "pending"), false},
		{"failed proposal", approval("failed", "closed"), false},
		{"unconsumed", approval("completed", "approved"), false},
		{"cancelled after use", approval("cancelled", "used"), false},
		{"refused without review", strings.Replace(approval("stopped", "refused"), historyOutgoingID, messageID, 1), false},
		{"leaked venue", strings.Replace(approval("accepted", "approved"), "}]", `,"venue":"juniper"}]`, 1), false},
		{"outgoing", strings.Replace(page, "@alex/muse", "@alex/nova", 1), true},
		{"accepted", accepted, true},
		{"declined", strings.Replace(changed, "requested", "declined", 1), true},
		{"completed", strings.Replace(changed, "requested", "completed", 1), true},
		{"failed", strings.Replace(changed, "requested", "failed", 1), true},
		{"cancelled", strings.Replace(changed, "requested", "cancelled", 1), true},
		{"expired before acceptance", strings.Replace(page, "requested", "expired", 1), true},
		{"stopped after acceptance", strings.NewReplacer("requested", "stopped", "true", "false").Replace(changed), true},
		{"missing enabled", `{"items":[]}`, false},
		{"null enabled", `{"enabled":null,"items":[]}`, false},
		{"null items", `{"enabled":true,"items":null}`, false},
		{"unknown state", strings.Replace(page, "requested", "approved", 1), false},
		{"disabled open task", strings.Replace(accepted, "true", "false", 1), false},
		{"wrong owner", strings.Replace(page, "@alex/", "@sam/", 1), false},
		{"invalid requester", strings.Replace(page, "@alex/muse", "@alex/Bad", 1), false},
		{"multiple peers", strings.Replace(page, "]", ","+strings.Replace(other, "@alex/muse", "@alex/other", 1)+"]", 1), false},
		{"wrong deadline", strings.Replace(page, taskDeadline, "2026-12-14T00:00:00.1Z", 1), false},
		{"invalid id", strings.Replace(page, messageID, messageID+"=", 1), false},
		{"invalid latest", strings.Replace(accepted, historyOutgoingID, historyOutgoingID[:21]+"B", 1), false},
		{"unexplained transition", changed, false},
		{"missing transition", strings.Replace(page, "requested", "completed", 1), false},
		{"duplicate task", strings.Replace(page, "]", ","+taskItemJSON+"]", 1), false},
		{"reused transition", strings.Replace(accepted, "]", ","+other+"]", 1), false},
		{"leaked result", strings.Replace(page, "}]", `,"result":"private"}]`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "tasks", tc.response)
			out, err := s.Call(t.Context(), "tasks", []byte(historyTarget))
			if tc.ok {
				data, e := json.Marshal(out)
				if err != nil || e != nil || !sameJSON(data, []byte(tc.response)) {
					t.Fatal("valid task metadata lost")
				}
			} else if err != errUnavailable || out != nil {
				t.Fatal("malformed task metadata did not fail closed")
			}
		})
	}
}

func TestTaskWriteReceipts(t *testing.T) {
	for _, response := range []string{`{"id":"bad"}`, `{"id":"` + messageID + `"}`, `{"id":"` + historyOutgoingID + `","body":"private"}`} {
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			if r.URL.Path == "/api/client/identity" {
				json.MarshalWrite(w, p.identity)
				return
			}
			io.WriteString(w, response)
		})
		if out, err := s.Call(t.Context(), "task-update", []byte(taskAcceptJSON)); err != errUnavailable || out != nil {
			t.Fatal("accepted an invalid transition receipt")
		}
	}
}
