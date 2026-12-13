//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	reservationSlot   = "2026-12-14T12:00:00Z"
	reservationFields = `"threadId":"` + threadID + `","key":"-test","venue":"juniper","slot":"` + reservationSlot + `"`
	proposeJSON       = `{` + reservationFields + `,"deadline":"` + taskDeadline + `"}`
	executeJSON       = `{` + reservationFields + `,"taskId":"` + messageID + `"}`
)

func TestApprovalCLIArguments(t *testing.T) {
	for _, args := range [][]string{
		{"approval-request", threadID, "-test", "juniper", reservationSlot, taskDeadline},
		{"approval-execute", threadID, messageID, "-test", "willow", reservationSlot},
	} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != nil {
			t.Errorf("valid %s rejected", args[0])
		}
	}
	for _, args := range [][]string{
		{"approval-request", threadID, "-test", "juniper", reservationSlot},
		{"approval-request", threadID, "-test", "other", reservationSlot, taskDeadline},
		{"approval-request", threadID, "-test", "juniper", reservationSlot, reservationSlot},
		{"approval-request", threadID, "-test", "juniper", reservationSlot, taskDeadline, "extra"},
		{"approval-execute", threadID, messageID, "-test", "juniper"},
		{"approval-execute", threadID, messageID + "=", "-test", "juniper", reservationSlot},
		{"approval-execute", threadID, messageID, "bad key", "juniper", reservationSlot},
		{"approval-execute", threadID, messageID, "-test", "juniper", "2026-12-14T12:00:01Z"},
		{"approval-execute", threadID, messageID, "-test", "juniper", reservationSlot, taskDeadline},
	} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != errInput {
			t.Errorf("malformed %s accepted", args[0])
		}
	}
}

func TestApprovalArgumentsRejectedBeforeContact(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	for _, tc := range []struct{ name, body, wrong string }{
		{"approval-request", proposeJSON, executeJSON}, {"approval-execute", executeJSON, proposeJSON},
	} {
		for i, args := range []string{
			tc.wrong, "null", "{}", tc.body + tc.body,
			strings.Replace(tc.body, "threadId", "threadID", 1),
			strings.Replace(tc.body, threadID, threadID+"=", 1),
			strings.Replace(tc.body, "-test", "bad key", 1),
			strings.Replace(tc.body, "juniper", "Juniper", 1),
			strings.Replace(tc.body, `"juniper"`, "null", 1),
			strings.Replace(tc.body, reservationSlot, "2026-12-14T12:00:00+00:00", 1),
			strings.Replace(tc.body, reservationSlot, "2026-12-14T12:00:01Z", 1),
			`{"venue":"willow",` + tc.body[1:],
			`{"approval":"approved",` + tc.body[1:],
			`{"body":"text",` + tc.body[1:],
		} {
			if out, err := s.Call(t.Context(), tc.name, []byte(args)); out != nil || err != errInput {
				t.Errorf("%s case %d did not fail locally", tc.name, i)
			}
		}
	}
	for _, tc := range []struct{ name, args string }{
		{"approval-request", strings.Replace(proposeJSON, taskDeadline, reservationSlot, 1)},
		{"approval-execute", strings.Replace(executeJSON, messageID, messageID+"=", 1)},
	} {
		if out, err := s.Call(t.Context(), tc.name, []byte(tc.args)); out != nil || err != errInput {
			t.Errorf("invalid %s reached service", tc.name)
		}
	}
}

func TestApprovalReceipts(t *testing.T) {
	for _, tc := range []struct{ name, args string }{{"approval-request", proposeJSON}, {"approval-execute", executeJSON}} {
		replies := []string{taskReceiptJSON, "denied", "{}", `{"id":"bad"}`, `{"id":null}`,
			`{"id":"` + historyOutgoingID + `","venue":"juniper"}`,
			`{"id":"` + historyOutgoingID + `","id":"` + historyOutgoingID + `"}`,
		}
		if tc.name == "approval-execute" {
			replies = append(replies, `{"id":"`+messageID+`"}`)
		}
		for _, reply := range replies {
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				if r.Header.Get("Authorization") != "Bearer "+p.Keys["send"] {
					t.Error("wrong grant")
				}
				switch r.URL.Path {
				case "/api/client/identity":
					json.MarshalWrite(w, p.identity)
				case "/api/client/" + tc.name:
					if reply == "denied" {
						w.WriteHeader(http.StatusForbidden)
						io.WriteString(w, "private")
						return
					}
					io.WriteString(w, reply)
				default:
					t.Error("unexpected call")
				}
			})
			out, err := s.Call(t.Context(), tc.name, []byte(tc.args))
			switch reply {
			case taskReceiptJSON:
				if data, e := json.Marshal(out); err != nil || e != nil || string(data) != reply {
					t.Errorf("%s lost valid message ID", tc.name)
				}
			case "denied":
				if err != errDenied || out != nil {
					t.Errorf("%s failed to contain denial", tc.name)
				}
			default:
				if err != errUnavailable || out != nil {
					t.Errorf("%s accepted an invalid receipt", tc.name)
				}
			}
		}
	}
}
