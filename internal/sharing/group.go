package sharing

import "encoding/json/v2"

// GroupUpload binds a snapshot to the roster the sender reviewed. Group and
// direct envelopes have distinct required fields even when sharing file data.
type GroupUpload struct {
	GroupID  string `json:"groupId"`
	Audience string `json:"audience"`
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Files    []File `json:"files"`
}

type GroupManifest struct {
	GroupID string     `json:"groupId"`
	ID      string     `json:"id"`
	From    string     `json:"from"`
	Kind    string     `json:"kind"`
	Name    string     `json:"name"`
	Files   []FileInfo `json:"files"`
}

type GroupContent struct {
	GroupID string `json:"groupId"`
	ID      string `json:"id"`
	Path    string `json:"path"`
	Data    []byte `json:"data"`
	SHA256  string `json:"sha256"`
}

func ValidGroupUpload(u GroupUpload) bool {
	return recordID.MatchString(u.Audience) && validUpload(u.GroupID, u.Key, u.Kind, u.Name, u.Files)
}

func ValidGroupManifest(m GroupManifest) bool {
	return validManifest(m.GroupID, m.ID, m.From, m.Kind, m.Name, m.Files)
}

func (c *GroupContent) UnmarshalJSON(data []byte) error {
	var wire struct {
		GroupID string  `json:"groupId"`
		ID      string  `json:"id"`
		Path    string  `json:"path"`
		Data    *string `json:"data"`
		SHA256  string  `json:"sha256"`
	}
	if json.Unmarshal(data, &wire, json.RejectUnknownMembers(true)) != nil || !recordID.MatchString(wire.GroupID) || !recordID.MatchString(wire.ID) {
		return invalid
	}
	b, err := verifiedBytes(wire.Path, wire.Data, wire.SHA256)
	if err != nil {
		return err
	}
	*c = GroupContent{GroupID: wire.GroupID, ID: wire.ID, Path: wire.Path, Data: b, SHA256: wire.SHA256}
	return nil
}
