package sharing

import (
	"encoding/json/v2"
	"reflect"
	"strings"
	"testing"
)

func TestGroupSnapshots(t *testing.T) {
	u := GroupUpload{GroupID: thread, Audience: message, Key: "snapshot", Kind: "folder", Name: "Examples", Files: []File{{"demo/empty", []byte{}}}}
	m := GroupManifest{GroupID: thread, ID: message, From: "@alex/codex", Kind: u.Kind, Name: u.Name, Files: []FileInfo{{"demo/empty", 0, emptySHA}}}
	if !ValidGroupUpload(u) || !ValidGroupManifest(m) {
		t.Fatal("rejected valid empty file")
	}
	for _, bad := range []string{"", thread + "=", "AAAAAAAAAAAAAAAAAAAAAB"} {
		v := u
		v.Audience = bad
		if ValidGroupUpload(v) {
			t.Fatal("invalid audience accepted")
		}
		v = u
		v.GroupID = bad
		n := m
		n.GroupID = bad
		if ValidGroupUpload(v) || ValidGroupManifest(n) {
			t.Fatal("invalid group id accepted")
		}
	}
	u.Files[0].Path = "../file"
	m.Files[0].Path = "../file"
	if ValidGroupUpload(u) || ValidGroupManifest(m) {
		t.Fatal("unsafe path accepted")
	}
}

func TestGroupFetchWire(t *testing.T) {
	for _, data := range [][]byte{{}, {0, 255, 1}} {
		want := GroupContent{GroupID: thread, ID: message, Path: "sub/hello.txt", Data: data, SHA256: Digest(data)}
		encoded, err := json.Marshal(want)
		var got GroupContent
		if err != nil || json.Unmarshal(encoded, &got) != nil || !reflect.DeepEqual(want, got) {
			t.Fatal("group file did not round trip")
		}
		for _, pair := range [][2]string{{"groupId", "threadId"}, {thread, "bad"}, {message, "bad"}, {"sub/hello.txt", "../file"}, {want.SHA256, strings.Repeat("f", 64)}, {`"data":`, `"data":null,"extra":`}, {`"data":`, `"data":"","data":`}} {
			if json.Unmarshal([]byte(strings.Replace(string(encoded), pair[0], pair[1], 1)), new(GroupContent)) == nil {
				t.Errorf("accepted bad %q", pair[0])
			}
		}
		if json.Unmarshal(encoded, new(Content)) == nil {
			t.Error("direct fetch accepted group data")
		}
	}
}
