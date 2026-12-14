package agentclient

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/clientid"
)

var (
	errProfile = errors.New("profile unavailable")
	scopes     = []string{"read", "send", "listen"}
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

func keyDigest(key string) string {
	h := sha256.Sum256([]byte(key))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// Only enrollment derives the ID. A replacement key never changes it.
func (p profile) digests() clientid.Digests {
	return clientid.Digests{Read: keyDigest(p.Keys["read"]), Send: keyDigest(p.Keys["send"]), Listen: keyDigest(p.Keys["listen"])}
}

func decodeProfile(data []byte, port int) (profile, error) {
	var p profile
	if json.Unmarshal(data, &p, json.RejectUnknownMembers(true)) != nil || p.Version != 1 || p.Port != port ||
		!clientid.Valid(p.ID) || !clientapi.ValidAddress(p.Address) || len(p.Keys) != len(scopes) {
		return profile{}, errProfile
	}
	seen := map[string]bool{}
	for _, scope := range scopes {
		key := p.Keys[scope]
		if !clientapi.ValidToken(key) || seen[key] {
			return profile{}, errProfile
		}
		seen[key] = true
	}
	return p, nil
}
