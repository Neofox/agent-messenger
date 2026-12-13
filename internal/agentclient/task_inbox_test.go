//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
)

const (
	acceptanceID   = "BBBBBBBBBBBBBBBBBBBBBA"
	inboxRequested = `{"threadId":"` + threadID + `","id":"` + messageID + `","from":"@alex/muse","nextActor":"@alex/nova","nextAction":"decide","deadline":"` + taskDeadline + `","state":"requested","latest":"` + messageID + `"}`
	inboxAccepted  = `{"threadId":"` + threadID + `","id":"` + historyOutgoingID + `","from":"@alex/nova","nextActor":"@alex/muse","nextAction":"report","deadline":"` + taskDeadline + `","state":"accepted","latest":"` + acceptanceID + `"}`
)

func TestTaskInboxMetadata(t *testing.T) {
	page := func(items ...string) string {
		return `{"items":[` + strings.Join(items, ",") + `],"remaining":0}`
	}
	review := strings.Replace(inboxRequested, "}", `,"approval":"review"}`, 1)
	pending := strings.NewReplacer("report", "approve", "@alex/muse", "@alex", "}", `,"approval":"pending"}`).Replace(inboxAccepted)
	incoming := strings.Replace(pending, "@alex/nova", "@alex/muse", 1)
	approved := strings.NewReplacer("report", "execute", "}", `,"approval":"approved"}`).Replace(inboxAccepted)
	const laterID = "000000000000000000000A"
	later := strings.NewReplacer(threadID, "CCCCCCCCCCCCCCCCCCCCCA", "@alex/muse", "@alex/other", messageID, laterID, "00:00:00Z", "00:00:01Z").Replace(inboxRequested)
	const after = `{"after":"` + messageID + `"}`
	for _, tc := range []struct {
		name, args, response string
		ok                   bool
	}{
		{"both directions and peers", "", page(inboxRequested, inboxAccepted, later), true},
		{"outgoing pending hides peer", "", page(review, pending, later), true},
		{"incoming pending", "", page(incoming), true},
		{"approved", "", page(approved), true},
		{"recipient executes", "", page(strings.NewReplacer("@alex/nova", "@alex/muse", "@alex/muse", "@alex/nova").Replace(approved)), true},
		{"missing requester", "", page(strings.Replace(pending, `"from":"@alex/nova",`, "", 1)), false},
		{"wrong owner", "", page(strings.Replace(pending, `"@alex"`, `"@sam"`, 1)), false},
		{"foreign requester pending", "", page(strings.Replace(incoming, "@alex/muse", "@sam/muse", 1)), false},
		{"peer approves", "", page(strings.Replace(pending, `"@alex"`, `"@alex/muse"`, 1)), false},
		{"missing marker", "", page(strings.Replace(pending, `,"approval":"pending"`, "", 1)), false},
		{"review executes", "", page(strings.Replace(review, "decide", "execute", 1)), false},
		{"pending executes", "", page(strings.Replace(approved, "approved", "pending", 1)), false},
		{"approved reports", "", page(strings.Replace(approved, "execute", "report", 1)), false},
		{"owner executes", "", page(strings.Replace(approved, "@alex/muse", "@alex", 1)), false},
		{"leaked slot", "", page(strings.Replace(approved, "}", `,"slot":"private"}`, 1)), false},
		{"earlier ID after later deadline", `{"after":"` + historyOutgoingID + `"}`, page(later), true},
		{"empty continuation", after, page(), true},
		{"foreign requester", "", page(strings.Replace(inboxRequested, "@alex/muse", "@sam/muse", 1)), false},
		{"foreign actor", "", page(strings.Replace(inboxAccepted, "@alex/muse", "@sam/muse", 1)), false},
		{"invalid address", "", page(strings.Replace(inboxRequested, "@alex/muse", "@alex/Bad", 1)), false},
		{"self", "", page(strings.Replace(inboxAccepted, "@alex/muse", "@alex/nova", 1)), false},
		{"not a participant", "", page(strings.Replace(inboxAccepted, "@alex/nova", "@alex/other", 1)), false},
		{"thread changed peer", "", page(inboxRequested, strings.Replace(inboxAccepted, "@alex/muse", "@alex/other", 1)), false},
		{"peer changed thread", "", page(inboxRequested, strings.Replace(inboxAccepted, threadID, "CCCCCCCCCCCCCCCCCCCCCA", 1)), false},
		{"requested report", "", page(strings.Replace(inboxRequested, "decide", "report", 1)), false},
		{"accepted decision", "", page(strings.Replace(inboxAccepted, "report", "decide", 1)), false},
		{"closed task", "", page(strings.Replace(inboxAccepted, "accepted", "completed", 1)), false},
		{"unknown state", "", page(strings.Replace(inboxRequested, "requested", "pending", 1)), false},
		{"missing update", "", page(strings.Replace(inboxAccepted, acceptanceID, historyOutgoingID, 1)), false},
		{"unexpected update", "", page(strings.Replace(inboxRequested, `"latest":"`+messageID, `"latest":"`+acceptanceID, 1)), false},
		{"bad thread", "", page(strings.Replace(inboxRequested, threadID, threadID+"=", 1)), false},
		{"bad task ID", "", page(strings.ReplaceAll(inboxRequested, messageID, messageID[:21]+"B")), false},
		{"bad latest", "", page(strings.Replace(inboxAccepted, acceptanceID, acceptanceID[:21]+"B", 1)), false},
		{"echoed task", after, page(inboxRequested), false},
		{"anchor reused as latest", after, page(strings.Replace(inboxAccepted, acceptanceID, messageID, 1)), false},
		{"duplicate task", "", page(inboxRequested, strings.ReplaceAll(later, laterID, messageID)), false},
		{"latest used as task", "", page(inboxAccepted, strings.ReplaceAll(later, laterID, acceptanceID)), false},
		{"task used as latest", "", page(inboxRequested, strings.Replace(inboxAccepted, acceptanceID, messageID, 1)), false},
		{"reused latest", "", page(inboxAccepted, strings.Replace(inboxAccepted, historyOutgoingID, "DDDDDDDDDDDDDDDDDDDDDA", 1)), false},
		{"non-UTC", "", page(strings.Replace(inboxRequested, "00Z", "00+00:00", 1)), false},
		{"fractional", "", page(strings.Replace(inboxRequested, "00Z", "00.0Z", 1)), false},
		{"invalid date", "", page(strings.Replace(inboxRequested, "12-14", "02-29", 1)), false},
		{"deadline order", "", page(later, inboxAccepted), false},
		{"tie order", "", page(inboxAccepted, inboxRequested), false},
		{"null actor", "", page(strings.Replace(inboxAccepted, `"@alex/muse"`, "null", 1)), false},
		{"missing action", "", page(strings.Replace(inboxAccepted, `,"nextAction":"report"`, "", 1)), false},
		{"leaked body", "", page(strings.Replace(inboxRequested, "}", `,"body":"private"}`, 1)), false},
		{"duplicate field", "", page(strings.Replace(inboxAccepted, "}", `,"nextAction":"report"}`, 1)), false},
		{"leaked result", "", `{"items":[],"remaining":0,"result":"private"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "task-inbox", tc.response)
			out, err := s.Call(t.Context(), "task-inbox", []byte(tc.args))
			if tc.ok {
				data, e := json.Marshal(out)
				if err != nil || e != nil || !sameJSON(data, []byte(tc.response)) {
					t.Fatal("valid open task metadata lost")
				}
			} else if err != errUnavailable || out != nil {
				t.Fatal("malformed task inbox did not fail closed")
			}
		})
	}
}

func TestTaskInboxPagination(t *testing.T) {
	items := make([]string, 25)
	for i := range items {
		items[i] = strings.ReplaceAll(inboxRequested, messageID, fmt.Sprintf("%021dA", i))
	}
	items[24] = inboxAccepted
	first := `{"items":[` + strings.Join(items, ",") + `],"remaining":31,"next":"` + historyOutgoingID + `"}`
	s := historyTestSession(t, "task-inbox", first)
	out, err := s.Call(t.Context(), "task-inbox", nil)
	data, e := json.Marshal(out)
	if err != nil || e != nil || !sameJSON(data, []byte(first)) {
		t.Fatal("expected full page with continuation by task ID")
	}
	for _, tc := range []struct{ name, response string }{
		{"latest as cursor", strings.Replace(first, `"next":"`+historyOutgoingID, `"next":"`+acceptanceID, 1)},
		{"oversize", strings.Replace(first, `"items":[`, `"items":[`+inboxRequested+",", 1)},
		{"missing next", strings.Replace(first, `,"next":"`+historyOutgoingID+`"`, "", 1)},
		{"terminal next", strings.Replace(first, `"remaining":31`, `"remaining":0`, 1)},
		{"null next", `{"items":[],"remaining":0,"next":null}`},
		{"short", `{"items":[` + inboxRequested + `],"remaining":1,"next":"` + messageID + `"}`},
		{"null items", `{"items":null,"remaining":0}`},
		{"negative count", `{"items":[],"remaining":-1}`},
		{"missing count", `{"items":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "task-inbox", tc.response)
			if out, err := s.Call(t.Context(), "task-inbox", nil); out != nil || err != errUnavailable {
				t.Fatal("invalid task page returned")
			}
		})
	}
}
