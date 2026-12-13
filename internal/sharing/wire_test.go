package sharing

import (
	"encoding/json/v2"
	"testing"
)

func TestFetchRequiresCanonicalIDs(t *testing.T) {
	for _, field := range []string{"threadId", "groupId"} {
		for _, target := range []string{field, "id"} {
			for _, bad := range []string{"", thread + "=", thread[:21] + "B"} {
				wire := map[string]string{field: thread, "id": message, "data": "", "path": "a", "sha256": emptySHA}
				if bad == "" {
					delete(wire, target)
				} else {
					wire[target] = bad
				}
				data, err := json.Marshal(wire)
				if err != nil {
					t.Fatal(err)
				}
				var out any = new(Content)
				if field == "groupId" {
					out = new(GroupContent)
				}
				if json.Unmarshal(data, out) == nil {
					t.Errorf("accepted invalid %s in %s", target, data)
				}
			}
		}
	}
}

func TestWire(t *testing.T) {
	for _, tt := range []struct{ fields, digest string }{
		{`"data":null`, emptySHA},
		{`"data":"AB=="`, Digest([]byte{0})},
		{`"data":"YQ==\n"`, Digest([]byte("a"))},
		{`"data":"","extra":1`, emptySHA},
		{`"data":"","data":""`, emptySHA},
	} {
		file := `"path":"a",` + tt.fields + "}"
		content := `"id":"` + message + `","sha256":"` + tt.digest + `",` + file
		direct := `{"threadId":"` + thread + `",` + content
		group := `{"groupId":"` + thread + `",` + content
		if json.Unmarshal([]byte("{"+file), new(File)) == nil ||
			json.Unmarshal([]byte(direct), new(Content)) == nil ||
			json.Unmarshal([]byte(group), new(GroupContent)) == nil {
			t.Errorf("accepted invalid file fields %s", tt.fields)
		}
	}
	for _, wire := range []string{`{}`, `{"size":null}`, `{"size":0,"ignored":0}`, `{"size":0,"size":0}`} {
		if json.Unmarshal([]byte(wire), new(FileInfo)) == nil {
			t.Error("accepted missing size or unexpected fields")
		}
	}
	if json.Unmarshal([]byte(`{"path":"a"}`), new(File)) == nil {
		t.Fatal("missing data")
	}
	for _, data := range [][]byte{{}, {0}, {1, 255, 0}} {
		full, err := json.Marshal(Content{thread, message, "a", data, Digest(data)})
		var content Content
		if err != nil || json.Unmarshal(full, &content) != nil || content.Data == nil || string(content.Data) != string(data) {
			t.Fatal("content did not round trip")
		}
		encoded, err := json.Marshal(File{"a", data})
		var result File
		if err != nil || json.Unmarshal(encoded, &result) != nil || result.Data == nil || string(result.Data) != string(data) {
			t.Fatal("file did not round trip")
		}
	}
}
