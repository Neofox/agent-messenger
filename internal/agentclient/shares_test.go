//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAttachmentMarkers(t *testing.T) {
	for _, tc := range []struct {
		marker, kind, body string
		metadataOK, readOK bool
	}{
		{`"file"`, "note", "Shared a file.", true, true},
		{`"folder"`, "note", "Shared a folder.", true, true},
		{`"removed"`, "note", "Shared a file.", true, true},
		{`"removed"`, "note", "Shared a folder.", true, true},
		{`"file"`, "note", "Shared a folder.", true, false},
		{`"folder"`, "note", "private name", true, false},
		{`"removed"`, "note", "private name", true, false},
		{`"file"`, "request", "Shared a file.", false, false},
		{`"other"`, "note", "Shared a file.", false, false},
		{`""`, "note", "Shared a file.", false, false},
		{`null`, "note", "Shared a file.", false, false},
	} {
		fields := strings.TrimSuffix(strings.Replace(trustedNote, "note", tc.kind, 1), "}") + `,"attachment":` + tc.marker
		page := `{"items":[` + fields + `}],"remaining":0}`
		read := fields + `,"body":"` + tc.body + `"}`
		s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
			switch r.URL.Path {
			case "/api/client/identity":
				json.MarshalWrite(w, p.identity)
			case "/api/client/inbox":
				io.WriteString(w, page)
			case "/api/client/read":
				io.WriteString(w, read)
			}
		})
		for _, op := range []struct {
			name, args, response string
			valid                bool
		}{
			{"inbox", `{"view":"notes"}`, page, tc.metadataOK},
			{"read", targetJSON, read, tc.readOK},
		} {
			got, err := s.Call(t.Context(), op.name, []byte(op.args))
			data, e := json.Marshal(got)
			if op.valid && (err != nil || e != nil || !sameJSON(data, jsontext.Value(op.response))) ||
				!op.valid && (got != nil || err != errUnavailable) {
				t.Errorf("unexpected %s result for %s on %s", op.name, tc.marker, tc.kind)
			}
		}
	}
}

const (
	threadArg     = `{"threadId":"` + threadID + `"}`
	uploadStart   = `{"threadId":"` + threadID + `","key":"-retry","name":"patch","kind":"folder","files":[`
	inlineFiles   = uploadStart + `{"path":"z","text":"abc"},{"path":"a/b","text":""}]}`
	wireFiles     = uploadStart + `{"path":"a/b","data":""},{"path":"z","data":"YWJj"}]}`
	shareID       = `{"id":"` + messageID + `"}`
	manifest      = `{"threadId":"` + threadID + `","id":"` + messageID + `","from":"@sam/nova","kind":"folder","name":"patch","files":[{"path":"a/b","size":0,"sha256":"` + emptyHash + `"},{"path":"z","size":3,"sha256":"` + abcHash + `"}]}`
	shareList     = `{"items":[` + manifest + `]}`
	fetchStart    = `{"threadId":"` + threadID + `","id":"` + messageID + `","path":"a/b"`
	fetchArgs     = fetchStart + `}`
	emptyHash     = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	abcHash       = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	emptyContent  = fetchStart + `,"sha256":"` + emptyHash + `","data":""}`
	abcContent    = fetchStart + `,"sha256":"` + abcHash + `","data":"YWJj"}`
	binaryContent = fetchStart + `,"sha256":"a8100ae6aa1940d0b663bb31cd466142ebbdbd5187131b92d93818987832eb89","data":"/w=="}`
)

const (
	groupUploadStart = `{` + groupRef + `,"audience":"` + groupAudience + `","key":"-retry","name":"patch","kind":"folder","files":[`
	groupInline      = groupUploadStart + `{"path":"z","text":"abc"},{"path":"a/b","text":""}]}`
	groupWire        = groupUploadStart + `{"path":"a/b","data":""},{"path":"z","data":"YWJj"}]}`
)

// Use identical opaque IDs on both routes to exercise the field and scope boundary.
func groupFixture(raw string) string {
	return strings.NewReplacer(`"threadId"`, `"groupId"`, "@sam/nova", "@alex/one").Replace(raw)
}

func TestShareTools(t *testing.T) {
	other := strings.NewReplacer(messageID, groupAudience, "@alex/one", "@alex/two").Replace(groupFixture(manifest))
	multi := `{"items":[` + groupFixture(manifest) + "," + other + `]}`
	for _, tc := range []struct{ name, scope, args, wire, reply, want string }{
		{"share", "send", inlineFiles, wireFiles, shareID, shareID},
		{"group-share", "send", groupInline, groupWire, shareID, shareID},
		{"group-shares", "read", groupQuery, groupQuery, multi, multi},
		{"group-shares", "read", groupQuery, groupQuery, `{"items":[]}`, `{"items":[]}`},
		{"group-unshare", "send", groupTargetJSON, groupTargetJSON, groupTargetJSON, groupTargetJSON},
		{"group-fetch", "read", groupFixture(fetchArgs), groupFixture(fetchArgs), groupFixture(binaryContent), groupFixture(binaryContent)},
		{"group-fetch", "read", groupFixture(fetchArgs), groupFixture(fetchArgs), groupFixture(emptyContent), groupFixture(fetchStart + `,"sha256":"` + emptyHash + `","text":""}`)},
		{"group-fetch", "read", groupFixture(fetchArgs), groupFixture(fetchArgs), groupFixture(abcContent), groupFixture(fetchStart + `,"sha256":"` + abcHash + `","text":"abc"}`)},
		{"shares", "read", threadArg, threadArg, shareList, shareList},
		{"shares", "read", threadArg, threadArg, `{"items":[]}`, `{"items":[]}`},
		{"unshare", "send", targetJSON, targetJSON, targetJSON, targetJSON},
		{"fetch", "read", fetchArgs, fetchArgs, binaryContent, binaryContent},
		{"fetch", "read", fetchArgs, fetchArgs, emptyContent, fetchStart + `,"sha256":"` + emptyHash + `","text":""}`},
		{"fetch", "read", fetchArgs, fetchArgs, abcContent, fetchStart + `,"sha256":"` + abcHash + `","text":"abc"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
				route, want := tc.name, tc.wire
				if calls.Add(1) == 1 {
					route, want = "identity", `{"scope":"`+tc.scope+`"}`
					json.MarshalWrite(w, p.identity)
				} else {
					io.WriteString(w, tc.reply)
				}
				data, err := io.ReadAll(r.Body)
				if err != nil || r.Header.Get("Authorization") != "Bearer "+p.Keys[tc.scope] ||
					r.URL.RequestURI() != "/api/client/"+route || !sameJSON(data, jsontext.Value(want)) {
					t.Error("unexpected grant, method or payload")
				}
			})
			got, err := s.Call(t.Context(), tc.name, []byte(tc.args))
			data, e := json.Marshal(got)
			if err != nil || e != nil || calls.Load() != 2 || !sameJSON(data, jsontext.Value(tc.want)) {
				t.Fatalf("bad result or request count, error %v", err)
			}
		})
	}
}

func TestShareToolsRejectInvalidArgumentsLocally(t *testing.T) {
	s := openTestSession(t, func(http.ResponseWriter, *http.Request, profile) { t.Error("contacted dashboard") })
	for i, tc := range []struct{ name, args string }{
		{"group-share", inlineFiles},
		{"share", groupInline},
		{"group-share", groupWire},
		{"group-share", groupFixture(inlineFiles)},
		{"group-share", strings.Replace(groupInline, groupAudience, groupAudience[:21]+"B", 1)},
		{"group-share", strings.Replace(groupInline, groupID, groupID[:21]+"B", 1)},
		{"group-share", strings.Replace(groupInline, "-retry", "bad key", 1)},
		{"group-share", strings.Replace(groupInline, `"name":`, `"threadId":null,"name":`, 1)},
		{"group-share", strings.Replace(groupInline, `"text":""`, `"text":null`, 1)},
		{"group-share", strings.Replace(groupInline, `"path":`, `"source":"file","path":`, 1)},
		{"group-share", strings.Replace(groupInline, "a/b", "Z", 1)},
		{"group-shares", threadArg},
		{"group-shares", groupTargetJSON},
		{"group-fetch", fetchArgs},
		{"group-fetch", groupTargetJSON},
		{"group-fetch", strings.Replace(groupFixture(fetchArgs), "a/b", "../file", 1)},
		{"group-fetch", strings.Replace(groupFixture(fetchArgs), messageID, messageID[:21]+"B", 1)},
		{"group-unshare", targetJSON},
		{"group-unshare", strings.Replace(groupTargetJSON, "}", `,"scope":"read"}`, 1)},
		{"share", wireFiles},
		{"share", strings.Replace(inlineFiles, `"name":`, `"source":"/tmp/file","name":`, 1)},
		{"share", strings.Replace(inlineFiles, `"path":`, `"localPath":"/tmp/file","path":`, 1)},
		{"share", strings.Replace(inlineFiles, `,"text":""`, "", 1)},
		{"share", strings.Replace(inlineFiles, `"text":""`, `"text":null`, 1)},
		{"share", strings.Replace(inlineFiles, `"text":""`, `"text":"","text":"abc"`, 1)},
		{"share", strings.Replace(inlineFiles, `"text":""`, `"Text":""`, 1)},
		{"share", strings.Replace(inlineFiles, "a/b", "/tmp/file", 1)},
		{"share", strings.Replace(inlineFiles, "a/b", "z", 1)},
		{"share", strings.Replace(inlineFiles, "-retry", "bad key", 1)},
		{"share", strings.Replace(inlineFiles, threadID, threadID[:21]+"B", 1)},
		{"share", strings.Replace(inlineFiles, "folder", "file", 1)},
		{"share", uploadStart + `]}`},
		{"shares", targetJSON},
		{"shares", `{"threadId":null}`},
		{"unshare", strings.Replace(targetJSON, messageID, messageID+"=", 1)},
		{"fetch", targetJSON},
		{"fetch", fetchStart + `,"dest":"/tmp/file"}`},
		{"fetch", strings.Replace(fetchArgs, "a/b", "../file", 1)},
		{"fetch", strings.Replace(fetchArgs, messageID, messageID[:21]+"B", 1)},
	} {
		if got, err := s.Call(t.Context(), tc.name, []byte(tc.args)); got != nil || err != errInput {
			t.Errorf("accepted malformed arguments for %s case %d", tc.name, i)
		}
	}
}

func TestShareToolsRejectUntrustedResults(t *testing.T) {
	var many []string
	for i := range 9 {
		many = append(many, strings.Replace(manifest, messageID, strconv.Itoa(i)+messageID[1:], 1))
	}
	otherPeer := strings.Replace(many[1], "@sam/nova", "@sam/another", 1)
	for _, tc := range []struct {
		name, args string
		replies    []string
	}{
		{"group-share", groupInline, []string{groupTargetJSON, `{"id":null}`}},
		{"group-unshare", groupTargetJSON, []string{targetJSON, strings.Replace(groupTargetJSON, messageID, groupID, 1), strings.Replace(groupTargetJSON, groupID, groupAudience, 1)}},
		{"group-shares", groupQuery, []string{
			shareList, `{}`, `{"items":null}`,
			groupFixture(`{"items":[` + manifest + "," + manifest + `]}`),
			groupFixture(`{"items":[` + strings.Join(many, ",") + `]}`),
			strings.Replace(groupFixture(shareList), groupID, groupAudience, 1),
			strings.Replace(groupFixture(shareList), "@alex/one", "@sam/nova", 1),
			strings.Replace(groupFixture(shareList), "a/b", "../b", 1),
			strings.Replace(groupFixture(shareList), `"size":0,`, "", 1),
			strings.Replace(groupFixture(shareList), `"size":0`, `"size":0,"data":""`, 1),
		}},
		{"group-fetch", groupFixture(fetchArgs), []string{
			emptyContent,
			strings.Replace(groupFixture(emptyContent), groupID, groupAudience, 1),
			strings.Replace(groupFixture(emptyContent), messageID, groupID, 1),
			strings.Replace(groupFixture(emptyContent), "a/b", "other", 1),
			strings.Replace(groupFixture(emptyContent), emptyHash, abcHash, 1),
			strings.Replace(groupFixture(binaryContent), "/w==", "/x==", 1),
			strings.Replace(groupFixture(abcContent), `"data":`, `"threadId":null,"data":`, 1),
		}},
		{"share", inlineFiles, []string{`{}`, `{"id":null}`, strings.Replace(shareID, messageID, messageID[:21]+"B", 1), targetJSON}},
		{"unshare", targetJSON, []string{shareID, strings.Replace(targetJSON, messageID, threadID, 1)}},
		{"shares", threadArg, []string{
			`{}`, `{"items":null}`, `{"items":[null]}`,
			`{"items":[` + manifest + "," + manifest + `]}`,
			`{"items":[` + manifest + "," + otherPeer + `]}`,
			`{"items":[` + strings.Join(many, ",") + `]}`,
			strings.Replace(shareList, threadID, messageID, 1),
			strings.Replace(shareList, "@sam/nova", "@lisa!/nova", 1),
			strings.Replace(shareList, "a/b", "../b", 1),
			strings.Replace(shareList, `"size":0,`, "", 1),
			strings.Replace(shareList, `"size":0`, `"size":null`, 1),
			strings.Replace(shareList, `"size":0`, `"size":0,"data":""`, 1),
			strings.Replace(shareList, messageID, messageID[:21]+"B", 1),
		}},
		{"fetch", fetchArgs, []string{
			`{}`, strings.Replace(emptyContent, threadID, messageID, 1),
			strings.Replace(emptyContent, messageID, threadID, 1),
			strings.Replace(emptyContent, "a/b", "other", 1),
			strings.Replace(emptyContent, `,"data":""`, "", 1),
			strings.Replace(emptyContent, `"data":""`, `"data":null`, 1),
			strings.Replace(emptyContent, emptyHash, abcHash, 1),
			strings.Replace(binaryContent, "/w==", "/x==", 1),
			strings.Replace(abcContent, `"data":`, `"text":"abc","data":`, 1),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, reply := range tc.replies {
				s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
					if r.URL.Path == "/api/client/identity" {
						json.MarshalWrite(w, p.identity)
						return
					}
					io.WriteString(w, reply)
				})
				if got, err := s.Call(t.Context(), tc.name, []byte(tc.args)); got != nil || err != errUnavailable {
					t.Errorf("accepted malformed result or uncontrolled error on case %d: %v", i, err)
				}
			}
		})
	}
}

func TestShareWireBounds(t *testing.T) {
	var posts atomic.Int32
	s := openTestSession(t, func(w http.ResponseWriter, r *http.Request, p profile) {
		posts.Add(1)
		if r.URL.Path != "/api/client/share" && r.URL.Path != "/api/client/group-share" {
			t.Error("oversized request reached a non-share route")
		}
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "{}")
	})
	for _, tc := range []struct {
		route string
		size  int
		want  error
	}{
		{"group-share", 786432, nil}, {"group-share", 786433, errUnavailable},
		{"group-shares", 4097, errUnavailable}, {"group-fetch", 4097, errUnavailable}, {"group-unshare", 4097, errUnavailable},
		{"share", 786432, nil}, {"share", 786433, errUnavailable},
		{"send", 4097, errUnavailable}, {"shares", 4097, errUnavailable},
		{"fetch", 4097, errUnavailable}, {"unshare", 4097, errUnavailable},
	} {
		payload := strings.Repeat("a", tc.size-2)
		if err := s.client.post(t.Context(), tc.route, s.sendKey, payload, &struct{}{}); err != tc.want {
			t.Errorf("unexpected %s request cap at %d", tc.route, tc.size)
		}
	}
	if posts.Load() != 2 {
		t.Error("unexpected post count")
	}
}

func TestCLIDownloadChecksAllSelectedFilesBeforePublication(t *testing.T) {
	t.Run("direct", func(t *testing.T) {
		testCLIDownload(t, "", func(raw string) string { return raw })
	})
	t.Run("group", func(t *testing.T) {
		testCLIDownload(t, "group-", groupFixture)
	})
}

func testCLIDownload(t *testing.T, prefix string, fixture func(string) string) {
	for _, tc := range []struct {
		name, selected, want, summary string
		fetches                       int32
	}{
		{"folder", "", "", `"bytes":3,"files":2`, 2},
		{"selected", "a/b", "", `"bytes":0,"files":1`, 1},
		{"absent", "other", "invalid input", "", 0},
		{"removed", "", "denied", "", 0},
		{"withdrawn", "", "denied", "", 1},
		{"digest changed", "", "unavailable", "", 2},
		{"size changed", "", "unavailable", "", 2},
		{"revoked", "", "denied", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p profile
			var fetches atomic.Int32
			dest := filepath.Join(t.TempDir(), "copy")
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				if r.Header.Get("Authorization") != "Bearer "+p.Keys["read"] {
					t.Error("wrong grant")
				}
				switch r.URL.Path {
				case "/api/client/identity":
					json.MarshalWrite(w, p.identity)
				case "/api/client/" + prefix + "shares":
					list := fixture(shareList)
					if tc.name == "removed" {
						list = `{"items":[]}`
					}
					if tc.name == "size changed" {
						list = strings.Replace(list, `"size":3`, `"size":4`, 1)
					}
					if tc.name == "digest changed" {
						list = strings.Replace(list, abcHash, emptyHash, 1)
					}
					io.WriteString(w, list)
				case "/api/client/" + prefix + "fetch":
					if _, err := os.Lstat(dest); !os.IsNotExist(err) {
						t.Error("partially published download")
					}
					data, err := io.ReadAll(r.Body)
					req, reply := fetchArgs, emptyContent
					n := fetches.Add(1)
					if n == 2 {
						req = strings.Replace(fetchArgs, "a/b", "z", 1)
						reply = strings.Replace(abcContent, "a/b", "z", 1)
					}
					if err != nil || !sameJSON(data, jsontext.Value(fixture(req))) {
						t.Error("wrong file request")
					}
					if tc.name == "withdrawn" || tc.name == "revoked" && n == 2 {
						http.Error(w, "private diagnostic", 403)
						return
					}
					io.WriteString(w, fixture(reply))
				default:
					t.Error("unexpected route")
				}
			}))
			port := server.Listener.Addr().(*net.TCPAddr).Port
			profileFile, p := sessionProfile(t, "@alex/nova", port)
			server.Start()
			defer server.Close()
			args := []string{"-port", strconv.Itoa(port), "-profile", profileFile, prefix + "fetch", threadID, messageID, dest}
			if tc.selected != "" {
				args = append(args, tc.selected)
			}
			var out bytes.Buffer
			code := Run(args, passPipe(t, sessionPass), &out, io.Discard)
			if fetches.Load() != tc.fetches {
				t.Errorf("got %d fetches, want %d", fetches.Load(), tc.fetches)
			}
			if tc.want != "" {
				if _, err := os.Lstat(dest); code != 1 || !os.IsNotExist(err) || !sameJSON(out.Bytes(), jsontext.Value(`{"error":"`+tc.want+`"}`)) {
					t.Fatal("unexpected error or incomplete destination")
				}
				return
			}
			if code != 0 || !sameJSON(out.Bytes(), jsontext.Value(strings.TrimSuffix(fixture(targetJSON), "}")+","+tc.summary+"}")) {
				t.Fatal("unexpected download result")
			}
			empty := dest
			if tc.selected == "" {
				empty = filepath.Join(dest, "a", "b")
				if b, err := os.ReadFile(filepath.Join(dest, "z")); err != nil || string(b) != "abc" {
					t.Fatal("missing folder content")
				}
			}
			if b, err := os.ReadFile(empty); err != nil || len(b) != 0 {
				t.Fatal("missing empty file")
			}
		})
	}
}
