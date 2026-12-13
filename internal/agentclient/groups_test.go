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
	groupID           = "-AAAAAAAAAAAAAAAAAAAAA"
	groupAudience     = "BBBBBBBBBBBBBBBBBBBBBA"
	groupRef          = `"groupId":"` + groupID + `"`
	groupQuery        = `{` + groupRef + `}`
	groupTargetJSON   = `{` + groupRef + `,"id":"` + messageID + `"}`
	groupProposalJSON = `{"name":"team-1","key":"-proposal","peers":["@alex/two","@alex/one"]}`
	groupSendJSON     = `{` + groupRef + `,"audience":"` + groupAudience + `","key":"k","body":" test "}`
	groupMembers      = `"members":["@alex/nova","@alex/one"]`
	groupFields       = groupRef + `,"name":"team-1","project":"lab",` + groupMembers
	groupPending      = `{` + groupFields + `,"state":"pending","unread":0,"audience":""}`
	groupActive       = `{` + groupFields + `,"state":"active","unread":1,"audience":"` + groupAudience + `"}`
	groupPost         = groupRef + `,"id":"` + messageID + `","from":"@alex/one","at":"2026-12-13T00:00:00Z","replyTo":""`
	groupBody         = `{` + groupPost + `,"body":" text "}`
	groupPageJSON     = `{"items":[{` + groupPost + `}],"remaining":0}`
)

func TestGroupArgumentsRejectedBeforeContact(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	for _, tc := range []struct{ name, args string }{
		{"group-start", `{"name":"lab","key":"k","peers":[]}`},
		{"group-start", `{"name":"lab","key":"k","peers":["@alex/a","@alex/b","@alex/c","@alex/d","@alex/e","@alex/f","@alex/g","@alex/h"]}`},
		{"group-start", strings.Replace(groupProposalJSON, "team-1", "Team", 1)},
		{"group-start", strings.Replace(groupProposalJSON, "-proposal", "bad key", 1)},
		{"group-start", strings.Replace(groupProposalJSON, "@alex/one", "@alex/two", 1)},
		{"group-start", strings.Replace(groupProposalJSON, "@alex/one", "@alex/nova", 1)},
		{"group-start", strings.Replace(groupProposalJSON, "@alex/one", "@sam/one", 1)},
		{"group-start", strings.Replace(groupProposalJSON, "@alex/one", "@alex/One", 1)},
		{"group-start", strings.Replace(groupProposalJSON, `"@alex/one"`, "null", 1)},
		{"group-start", strings.Replace(groupProposalJSON, `"peers"`, `"Peers"`, 1)},
		{"group-start", strings.Replace(groupProposalJSON, `"peers"`, `"body":"extra","peers"`, 1)},
		{"group-start", strings.Replace(groupProposalJSON, `"peers"`, `"peers":[],"peers"`, 1)},
		{"groups", `{"project":"lab"}`},
		{"groups", "null"},
		{"group-inbox", `{` + groupRef + `,"after":""}`},
		{"group-inbox", `{` + groupRef + `,"before":"` + messageID + `"}`},
		{"group-history", `{` + groupRef + `,"before":null}`},
		{"group-history", `{` + groupRef + `,"after":"` + messageID + `"}`},
		{"group-history", `{"groupId":"` + groupID[:21] + `B"}`},
		{"group-send", strings.Replace(groupSendJSON, groupAudience, groupAudience[:21]+"B", 1)},
		{"group-send", strings.Replace(groupSendJSON, groupID, "", 1)},
		{"group-send", strings.Replace(groupSendJSON, " test ", strings.Repeat("가", 171), 1)},
		{"group-send", strings.Replace(groupSendJSON, " test ", " ", 1)},
		{"group-send", strings.Replace(groupSendJSON, `"k"`, `"bad key"`, 1)},
		{"group-send", strings.Replace(groupSendJSON, "}", `,"replyTo":null}`, 1)},
		{"group-send", strings.Replace(groupSendJSON, "}", `,"replyTo":""}`, 1)},
		{"group-send", strings.Replace(groupSendJSON, "}", `,"port":"1234"}`, 1)},
		{"group-read", targetJSON},
		{"group-read", strings.Replace(groupTargetJSON, messageID, messageID[:21]+"B", 1)},
		{"group-ack", strings.Replace(groupTargetJSON, "}", `,"scope":"send"}`, 1)},
	} {
		if got, err := s.Call(t.Context(), tc.name, []byte(tc.args)); got != nil || err != errInput {
			t.Errorf("%s accepted invalid arguments", tc.name)
		}
	}
}

func TestGroupWritesRejectMalformedResults(t *testing.T) {
	for _, tc := range []struct{ name, args, result string }{
		{"group-start", groupProposalJSON, `{"id":"` + groupID[:21] + `B"}`},
		{"group-send", groupSendJSON, `{"id":"` + messageID + `","body":"private"}`},
	} {
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			if r.URL.Path == "/api/client/identity" {
				json.MarshalWrite(w, p.identity)
				return
			}
			io.WriteString(w, tc.result)
		})
		if got, err := s.Call(t.Context(), tc.name, []byte(tc.args)); got != nil || err != errUnavailable {
			t.Errorf("%s returned malformed write result", tc.name)
		}
	}
}

func TestGroupsRejectUntrustedRoster(t *testing.T) {
	list := func(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }
	replaced := func(old, new string) string { return list(strings.Replace(groupActive, old, new, 1)) }
	for _, tc := range []struct{ name, result string }{
		{"missing items", "{}"},
		{"null items", `{"items":null}`},
		{"duplicate group", list(groupActive, groupPending)},
		{"duplicate name", list(groupActive, strings.Replace(groupPending, groupID, messageID, 1))},
		{"mixed projects", list(groupActive, strings.NewReplacer(groupID, messageID, "team-1", "team-2", "lab", "another").Replace(groupPending))},
		{"invalid name", replaced("team-1", "Team")},
		{"household", replaced("lab", "household")},
		{"missing self", replaced("@alex/nova", "@alex/alt")},
		{"duplicate member", replaced("@alex/one", "@alex/nova")},
		{"other owner", replaced("@alex/one", "@sam/one")},
		{"unsorted members", replaced("@alex/one", "@alex/alpha")},
		{"single member", replaced(`,"@alex/one"`, "")},
		{"inactive", replaced("active", "closed")},
		{"null unread", replaced(`"unread":1`, `"unread":null`)},
		{"invalid unread", replaced(`"unread":1`, `"unread":-1`)},
		{"missing audience", list(strings.Replace(groupPending, `,"audience":""`, "", 1))},
		{"bad audience", replaced(groupAudience, groupAudience[:21]+"B")},
		{"pending audience", list(strings.Replace(groupPending, `"audience":""`, `"audience":"`+groupAudience+`"`, 1))},
		{"pending unread", list(strings.Replace(groupPending, `"unread":0`, `"unread":1`, 1))},
		{"owner only field", replaced(groupMembers, groupMembers+`,"ownerUnread":2`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, "groups", tc.result)
			if got, err := s.Call(t.Context(), "groups", nil); got != nil || err != errUnavailable {
				t.Fatal("expected controlled error without roster data")
			}
		})
	}
}

func TestGroupMessagesRejectMalformedReplies(t *testing.T) {
	for _, tc := range []struct{ name, args, result string }{
		{"group-ack", groupTargetJSON, strings.Replace(groupTargetJSON, messageID, groupAudience, 1)},
		{"group-ack", groupTargetJSON, strings.Replace(groupTargetJSON, groupID, groupAudience, 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, messageID, groupAudience, 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, groupID, groupAudience, 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, " text ", " ", 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, " text ", strings.Repeat("가", 171), 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, `"replyTo":""`, `"replyTo":null`, 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, `"replyTo":""`, `"replyTo":"`+messageID+`"`, 1)},
		{"group-inbox", groupQuery, strings.Replace(groupPageJSON, "@alex/one", "@alex/nova", 1)},
		{"group-inbox", groupQuery, strings.Replace(groupPageJSON, "@alex/one", "@sam/one", 1)},
		{"group-inbox", groupQuery, strings.Replace(groupPageJSON, groupID, groupAudience, 1)},
		{"group-inbox", `{` + groupRef + `,"after":"` + messageID + `"}`, groupPageJSON},
		{"group-history", `{` + groupRef + `,"before":"` + messageID + `"}`, groupPageJSON},
		{"group-history", groupQuery, strings.Replace(groupPageJSON, "00:00:00Z", "00:00:00+01:00", 1)},
		{"group-read", groupTargetJSON, strings.Replace(groupBody, "00:00:00Z", "00:00:00.1234567891Z", 1)},
		{"group-history", groupQuery, strings.Replace(groupPageJSON, "00:00:00Z", "00:00:00.1234567891Z", 1)},
		{"group-inbox", groupQuery, strings.Replace(groupPageJSON, "00:00:00Z", "00:00:00.1234567891Z", 1)},
		{"group-history", groupQuery, strings.Replace(groupPageJSON, `,"replyTo":""`, "", 1)},
		{"group-history", groupQuery, strings.Replace(groupPageJSON, "{"+groupPost+"}", groupBody, 1)},
		{"group-history", groupQuery, `{"items":[],"remaining":0,"next":null}`},
		{"group-inbox", groupQuery, `{"items":null,"remaining":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyTestSession(t, tc.name, tc.result)
			if got, err := s.Call(t.Context(), tc.name, []byte(tc.args)); got != nil || err != errUnavailable {
				t.Fatal("expected controlled error without message data")
			}
		})
	}
}

func TestGroupPageLimits(t *testing.T) {
	long := `{"items":[` + strings.Replace(groupActive, `"unread":1`, `"unread":250`, 1) + `]}`
	s := historyTestSession(t, "groups", long)
	if _, err := s.Call(t.Context(), "groups", []byte("{}")); err != nil {
		t.Fatal("valid group with many unread posts", err)
	}
	items := make([]string, 25)
	for i := range items {
		items[i] = "{" + strings.Replace(groupPost, messageID, fmt.Sprintf("%021dA", i), 1) + "}"
	}
	const last = "000000000000000000024A"
	full := `{"items":[` + strings.Join(items, ",") + `],"remaining":250,"next":"` + last + `"}`
	for _, tc := range []struct{ name, cursor string }{{"group-history", "before"}, {"group-inbox", "after"}} {
		s := historyTestSession(t, tc.name, full)
		out, err := s.Call(t.Context(), tc.name, []byte(groupQuery))
		data, encodeErr := json.Marshal(out)
		if err != nil || encodeErr != nil || !sameJSON(data, jsontext.Value(full)) {
			t.Fatal("expected one full page and continuation")
		}
		withCursor := `{` + groupRef + `,"` + tc.cursor + `":"` + messageID + `"}`
		if got, err := s.Call(t.Context(), tc.name, []byte(withCursor)); got == nil || err != nil {
			t.Fatal("valid continuation with many posts")
		}
	}
}

func TestGroupCLIArguments(t *testing.T) {
	for _, args := range [][]string{
		{"group-start", "team", "retry"}, {"group-start", "Team", "key", "@alex/one"},
		{"group-start", "team", "key", "@alex/one", "@alex/one"}, {"groups", "extra"},
		{"group-send", groupID, groupAudience, "k", "body"}, {"group-send", groupID, groupAudience[:21] + "B", "k"},
		{"group-send", groupID, "k"}, {"group-inbox", groupID, ""}, {"group-history", groupID, messageID, "extra"},
		{"group-share", groupID, "k", "dir"}, {"group-share", groupID, groupAudience, "bad key", "dir"},
		{"group-share", groupID, groupAudience[:21] + "B", "k", "dir"}, {"group-share", groupID, groupAudience, "k", ""},
		{"group-shares", groupID, messageID}, {"group-shares", groupID[:21] + "B"},
		{"group-fetch", groupID, messageID}, {"group-fetch", groupID, messageID, "", "file"},
		{"group-fetch", groupID, messageID, "dest", "../file"}, {"group-unshare", groupID, messageID + "="},
		{"group-read", groupID}, {"group-ack", groupID, messageID + "="},
	} {
		if _, err := parse(append([]string{"-profile", "a"}, args...)); err != errInput {
			t.Errorf("accepted invalid %s arguments", args[0])
		}
	}
	for _, input := range []string{sessionPass, sessionPass + "  \n", sessionPass + strings.Repeat("가", 171) + "\n", sessionPass + "one\ntwo\n"} {
		if _, _, err := (command{action: "group-send"}).readInput(passPipe(t, input), io.Discard); err != errInput {
			t.Error("accepted invalid stdin")
		}
	}
}

func TestGroupAttachmentMarkers(t *testing.T) {
	for _, tc := range []struct {
		fields, body       string
		metadataOK, readOK bool
	}{
		{"", "Shared a file.", true, true},
		{`,"attachment":"file"`, "Shared a file.", true, true},
		{`,"attachment":"folder"`, "Shared a folder.", true, true},
		{`,"attachment":"removed"`, "Shared a folder.", true, true},
		{`,"attachment":"file"`, "Shared a folder.", true, false},
		{`,"attachment":"removed"`, "private name", true, false},
		{`,"attachment":"file","name":"private"`, "Shared a file.", false, false},
		{`,"attachment":"file","path":"private"`, "Shared a file.", false, false},
		{`,"attachment":"file","sha256":"private"`, "Shared a file.", false, false},
		{`,"attachment":"other"`, "Shared a file.", false, false},
		{`,"attachment":null`, "Shared a file.", false, false},
		{`,"attachment":""`, "Shared a file.", false, false},
		{`,"attachment":"file","replyTo":"` + groupAudience + `"`, "Shared a file.", false, false},
	} {
		fields := groupPost + tc.fields
		if strings.Contains(tc.fields, "replyTo") {
			fields = strings.Replace(fields, `,"replyTo":""`, "", 1)
		}
		page := `{"items":[{` + fields + `}],"remaining":0}`
		read := `{` + fields + `,"body":"` + tc.body + `"}`
		for _, op := range []struct {
			name, args, response string
			valid                bool
		}{
			{"group-history", groupQuery, page, tc.metadataOK},
			{"group-inbox", groupQuery, page, tc.metadataOK},
			{"group-read", groupTargetJSON, read, tc.readOK},
		} {
			s := historyTestSession(t, op.name, op.response)
			got, err := s.Call(t.Context(), op.name, []byte(op.args))
			data, e := json.Marshal(got)
			if op.valid && (err != nil || e != nil || !sameJSON(data, jsontext.Value(op.response))) ||
				!op.valid && (got != nil || err != errUnavailable) {
				t.Errorf("unexpected %s attachment result", op.name)
			}
		}
	}
}
