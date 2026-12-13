package sharing

import (
	"encoding/json/v2"
	"testing"
)

func TestWire(t *testing.T) {
	for _, wire := range []string{`{}`, `{"data":null}`, `{"data":"AB=="}`, `{"data":"YQ==\n"}`, `{"data":"","extra":1}`, `{"data":"","data":""}`} {
		wire = `{"path":"a",` + wire[1:]
		if json.Unmarshal([]byte(wire), new(File)) == nil || json.Unmarshal([]byte(wire), new(Content)) == nil {
			t.Error("accepted missing or noncanonical file bytes")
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
