package sharing

import (
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"strings"

	"agent-messenger/internal/clientapi"
)

var invalid = errors.New("invalid snapshot field")

// Zero bytes and a zero length are meaningful. Missing or null fields are
// never interchangeable with them. A decoder must also reject unknown keys
// inside these objects, even when a caller decodes into a larger envelope.
func decodeBytes(raw *string) ([]byte, error) {
	if raw == nil || len(*raw) > base64.StdEncoding.EncodedLen(MaxBytes) || strings.ContainsAny(*raw, "\r\n") {
		return nil, invalid
	}
	data, err := base64.StdEncoding.Strict().DecodeString(*raw)
	if err != nil || len(data) > MaxBytes {
		return nil, invalid
	}
	return data, nil
}

func (f *File) UnmarshalJSON(data []byte) error {
	var wire struct {
		Path string  `json:"path"`
		Data *string `json:"data"`
	}
	if json.Unmarshal(data, &wire, json.RejectUnknownMembers(true)) != nil || !ValidPath(wire.Path) {
		return invalid
	}
	b, err := decodeBytes(wire.Data)
	if err != nil {
		return err
	}
	*f = File{Path: wire.Path, Data: b}
	return nil
}

func (f *FileInfo) UnmarshalJSON(data []byte) error {
	var wire struct {
		Path   string `json:"path"`
		Size   *int   `json:"size"`
		SHA256 string `json:"sha256"`
	}
	if json.Unmarshal(data, &wire, json.RejectUnknownMembers(true)) != nil || wire.Size == nil {
		return invalid
	}
	*f = FileInfo{Path: wire.Path, Size: *wire.Size, SHA256: wire.SHA256}
	return nil
}

type contentFields struct {
	ID     string  `json:"id"`
	Path   string  `json:"path"`
	Data   *string `json:"data"`
	SHA256 string  `json:"sha256"`
}

func (f contentFields) verifiedBytes(conversation string) ([]byte, error) {
	if !clientapi.ValidID(conversation) || !clientapi.ValidID(f.ID) || !ValidPath(f.Path) {
		return nil, invalid
	}
	b, err := decodeBytes(f.Data)
	if err != nil || Digest(b) != f.SHA256 {
		return nil, invalid
	}
	return b, nil
}

func (c *Content) UnmarshalJSON(data []byte) error {
	var wire struct {
		ThreadID string `json:"threadId"`
		contentFields
	}
	if json.Unmarshal(data, &wire, json.RejectUnknownMembers(true)) != nil {
		return invalid
	}
	b, err := wire.verifiedBytes(wire.ThreadID)
	if err != nil {
		return err
	}
	*c = Content{ThreadID: wire.ThreadID, ID: wire.ID, Path: wire.Path, Data: b, SHA256: wire.SHA256}
	return nil
}
