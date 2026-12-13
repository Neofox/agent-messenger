package agentclient

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"regexp"

	"agent-messenger/internal/clientid"
)

// TerminalAddressPattern is shared by the client and the MCP tool schema.
const TerminalAddressPattern = `^@(alex|sam)/[a-z][a-z0-9_-]{0,31}$`

var (
	errProfile     = errors.New("profile unavailable")
	addressPattern = regexp.MustCompile(TerminalAddressPattern)
	scopes         = []string{"read", "send", "listen"}
)

type identity struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}

type profile struct {
	identity
	Version int               `json:"version"`
	Port    int               `json:"port"`
	Keys    map[string]string `json:"keys"`
}

func encoded(s string, n int) bool {
	enc := base64.RawURLEncoding.Strict()
	if len(s) != enc.EncodedLen(n) {
		return false
	}
	b, err := enc.DecodeString(s)
	return err == nil && len(b) == n
}

func newProfile(address string, port int) (profile, error) {
	p := profile{Version: 1, Port: port, Keys: make(map[string]string)}
	p.Address = address
	for _, scope := range scopes {
		var key [32]byte
		rand.Read(key[:])
		p.Keys[scope] = base64.RawURLEncoding.EncodeToString(key[:])
	}
	var err error
	p.ID, err = p.digests().ID()
	return p, err
}

// Only enrollment derives the ID. A replacement key never changes it.
func (p profile) digests() clientid.Digests {
	digest := func(scope string) string {
		h := sha256.Sum256([]byte(p.Keys[scope]))
		return base64.RawURLEncoding.EncodeToString(h[:])
	}
	return clientid.Digests{Read: digest("read"), Send: digest("send"), Listen: digest("listen")}
}

func decodeProfile(data []byte, port int) (profile, error) {
	var p profile
	if json.Unmarshal(data, &p, json.RejectUnknownMembers(true)) != nil || p.Version != 1 || p.Port != port ||
		!clientid.Valid(p.ID) || !addressPattern.MatchString(p.Address) || len(p.Keys) != len(scopes) {
		return profile{}, errProfile
	}
	seen := map[string]bool{}
	for _, scope := range scopes {
		key := p.Keys[scope]
		if !encoded(key, 32) || seen[key] {
			return profile{}, errProfile
		}
		seen[key] = true
	}
	return p, nil
}
