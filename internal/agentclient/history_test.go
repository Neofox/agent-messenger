//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	historyTarget     = `{"threadId":"` + threadID + `"}`
	historyAnchor     = `{"threadId":"` + threadID + `","before":"` + messageID + `"}`
	historyOutgoingID = "AAAAAAAAAAAAAAAAAAAAAA"
	historyIncoming   = `{"threadId":"` + threadID + `","id":"` + messageID + `","from":"@sam/nova","to":"@alex/nova","at":"2026-12-13T00:00:00Z","replyTo":"` + historyOutgoingID + `","kind":"reply","type":"message"}`
	historyOutgoing   = `{"threadId":"` + threadID + `","id":"` + historyOutgoingID + `","from":"@alex/nova","to":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":"","kind":"request","type":"message"}`
	historySent       = `{"threadId":"` + threadID + `","id":"` + historyOutgoingID + `","from":"@alex/nova","to":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":"","kind":"request","type":"message","body":"  original text  "}`
)

func TestHistoryContinuesFromLastItem(t *testing.T) {
	items := make([]string, 25)
	for i := range items {
		items[i] = strings.Replace(historyIncoming, messageID, fmt.Sprintf("%021dA", i), 1)
	}
	const last = "000000000000000000024A"
	response := `{"items":[` + strings.Join(items, ",") + `],"remaining":250,"next":"` + last + `"}`
	s := historyTestSession(t, "history", response)
	out, err := s.Call(t.Context(), "history", []byte(historyTarget))
	data, encodeErr := json.Marshal(out)
	if err != nil || encodeErr != nil || !sameJSON(data, jsontext.Value(response)) {
		t.Fatal("expected one full page with a continuation")
	}
	for _, tc := range []struct{ name, args, result string }{
		{"count overflow", historyAnchor, strings.Replace(response, `"remaining":250`, `"remaining":9223372036854775807`, 1)},
		{"continuation differs from last item", historyTarget, strings.Replace(response, `"next":"`+last+`"`, `"next":"`+messageID+`"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "history", tc.result)
			if out, err := s.Call(t.Context(), "history", []byte(tc.args)); out != nil || err != errUnavailable {
				t.Fatal("expected a controlled error with no page data")
			}
		})
	}
}

func TestHistoryRejectsInvalidPage(t *testing.T) {
	page := func(items ...string) string {
		return `{"items":[` + strings.Join(items, ",") + `],"remaining":0}`
	}
	addField := func(item, field string) string {
		return strings.TrimSuffix(item, "}") + "," + field + "}"
	}
	for _, tc := range []struct{ name, args, result string }{
		{"echoed anchor", historyAnchor, page(historyIncoming)},
		{"duplicate ID", historyTarget, page(historyIncoming, strings.Replace(historyOutgoing, historyOutgoingID, messageID, 1))},
		{"thread mismatch", historyTarget, page(strings.Replace(historyIncoming, threadID, historyOutgoingID, 1))},
		{"same terminal", historyTarget, page(strings.Replace(historyIncoming, "@sam/nova", "@alex/nova", 1))},
		{"different terminal pair", historyTarget, page(strings.Replace(historyIncoming, "@alex/nova", "@sam/muse", 1))},
		{"inconsistent peer", historyTarget, page(historyIncoming, strings.Replace(historyOutgoing, "@sam/nova", "@sam/muse", 1))},
		{"cross-owner workflow", historyTarget, page(strings.Replace(historyIncoming, `"type":"message"`, `"type":"result"`, 1))},
		{"missing recipient", historyTarget, page(strings.Replace(historyOutgoing, `,"to":"@sam/nova"`, "", 1))},
		{"missing reply target", historyTarget, page(strings.Replace(historyOutgoing, `,"replyTo":""`, "", 1))},
		{"invalid reply target", historyTarget, page(strings.Replace(historyIncoming, historyOutgoingID, messageID, 1))},
		{"invalid time", historyTarget, page(strings.Replace(historyOutgoing, "00:00:00Z", "00:00:00+01:00", 1))},
		{"leaked body", historyTarget, page(addField(historyIncoming, `"body":"synthetic private body"`))},
		{"leaked share name", historyTarget, page(addField(historyIncoming, `"name":"synthetic share name"`))},
		{"leaked read status", historyTarget, page(addField(historyIncoming, `"read":false`))},
		{"leaked origin", historyTarget, page(addField(historyIncoming, `"origin":"trusted"`))},
		{"unknown attachment", historyTarget, page(addField(historyIncoming, `"attachment":"archive"`))},
		{"null attachment", historyTarget, page(addField(historyIncoming, `"attachment":null`))},
		{"empty attachment", historyTarget, page(addField(historyIncoming, `"attachment":""`))},
		{"attachment on reply", historyTarget, page(addField(historyIncoming, `"attachment":"file"`))},
		{"attachment on request", historyTarget, page(addField(historyOutgoing, `"attachment":"removed"`))},
		{"invalid next", historyTarget, `{"items":[],"remaining":0,"next":"` + messageID + `"}`},
		{"null next", historyTarget, `{"items":[],"remaining":0,"next":null}`},
		{"null items", historyTarget, `{"items":null,"remaining":0}`},
		{"no count", historyTarget, `{"items":[]}`},
		{"null count", historyTarget, `{"items":[],"remaining":null}`},
		{"negative count", historyTarget, `{"items":[],"remaining":-1}`},
		{"short page with a continuation", historyTarget, `{"items":[` + historyIncoming + `],"remaining":1,"next":"` + messageID + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "history", tc.result)
			if got, err := s.Call(t.Context(), "history", []byte(tc.args)); got != nil || err != errUnavailable {
				t.Fatal("expected a controlled error with no page data")
			}
		})
	}
}

func TestSentRejectsInvalidMessage(t *testing.T) {
	const args = `{"threadId":"` + threadID + `","id":"` + historyOutgoingID + `"}`
	const sharedSent = `{"threadId":"` + threadID + `","id":"` + historyOutgoingID + `","from":"@alex/nova","to":"@sam/nova","at":"2026-12-13T00:00:00Z","replyTo":"","kind":"note","type":"message","attachment":"removed","body":"Shared a folder."}`
	for _, tc := range []struct{ name, result string }{
		{"incoming direction", strings.Replace(historySent, `"from":"@alex/nova","to":"@sam/nova"`, `"from":"@sam/nova","to":"@alex/nova"`, 1)},
		{"wrong message", strings.Replace(historySent, historyOutgoingID, messageID, 1)},
		{"wrong thread", strings.Replace(historySent, threadID, messageID, 1)},
		{"wrong peer", strings.Replace(historySent, "@sam/nova", "@alex/nova", 1)},
		{"missing body", historyOutgoing},
		{"null body", strings.Replace(historySent, `"  original text  "`, "null", 1)},
		{"oversized body", strings.Replace(historySent, "  original text  ", strings.Repeat("가", 171), 1)},
		{"leaked receipt", strings.TrimSuffix(historySent, "}") + `,"receipt":"synthetic private value"}`},
		{"cross-owner approval", strings.NewReplacer(`"type":"message"`, `"type":"approval"`, `"kind":"request"`, `"kind":"note"`).Replace(historySent)},
		{"attachment type mismatch", strings.Replace(sharedSent, `"type":"message"`, `"type":"proposal"`, 1)},
		{"attachment body mismatch", strings.Replace(sharedSent, `"removed"`, `"file"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "sent", tc.result)
			if got, err := s.Call(t.Context(), "sent", []byte(args)); got != nil || err != errUnavailable {
				t.Fatal("expected a controlled error with no body data")
			}
		})
	}
	t.Run("withdrawn attachment retains its original marker text", func(t *testing.T) {
		s := historyTestSession(t, "sent", sharedSent)
		got, err := s.Call(t.Context(), "sent", []byte(args))
		data, encodeErr := json.Marshal(got)
		if err != nil || encodeErr != nil || !sameJSON(data, jsontext.Value(sharedSent)) {
			t.Fatal("unexpected result for a withdrawn attachment")
		}
	})
}

func historyTestSession(t *testing.T, operation, result string) *Session {
	t.Helper()
	return openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		if r.Header.Get("Authorization") != "Bearer "+p.Keys["read"] {
			t.Error("expected a read grant")
		}
		switch r.URL.Path {
		case "/api/client/identity":
			fmt.Fprintf(w, `{"id":%q,"address":%q}`, p.ID, p.Address)
		case "/api/client/" + operation:
			io.WriteString(w, result)
		default:
			t.Error("unexpected operation")
		}
	})
}
