package clientapi

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// These patterns also describe the wire format in MCP discovery and OpenAPI.
// IDs and tokens are canonical unpadded base64url for 16 and 32 bytes.
const (
	IDPattern       = `^[A-Za-z0-9_-]{21}[AQgw]$`
	TokenPattern    = `^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$`
	RetryKeyPattern = `^[A-Za-z0-9_-]{1,64}$`
	namePart        = `[a-z][a-z0-9_-]{0,31}`
	NamePattern     = "^" + namePart + "$"
	AddressPattern  = "^@" + namePart + "/" + namePart + "$"
)

var (
	recordID = regexp.MustCompile(IDPattern)
	token    = regexp.MustCompile(TokenPattern)
	retryKey = regexp.MustCompile(RetryKeyPattern)
	name     = regexp.MustCompile(NamePattern)
	address  = regexp.MustCompile(AddressPattern)
)

func ValidID(s string) bool       { return recordID.MatchString(s) }
func ValidToken(s string) bool    { return token.MatchString(s) }
func ValidRetryKey(s string) bool { return retryKey.MatchString(s) }
func ValidName(s string) bool     { return name.MatchString(s) }
func ValidAddress(s string) bool  { return address.MatchString(s) }

func ValidText(text string) bool {
	return len(text) <= 512 && utf8.ValidString(text) && strings.TrimSpace(text) != ""
}

func ValidMessage(key, text string) bool {
	return ValidRetryKey(key) && ValidText(text)
}

// GroupProposal checks only the wire format. The sender's identity and
// project determine whether these peers are eligible.
type GroupProposal struct {
	Name  string   `json:"name"`
	Key   string   `json:"key"`
	Peers []string `json:"peers"`
}

func (p GroupProposal) Valid() bool {
	if !ValidName(p.Name) || !ValidRetryKey(p.Key) || len(p.Peers) < 1 || len(p.Peers) > 7 {
		return false
	}
	seen := make(map[string]bool)
	for _, peer := range p.Peers {
		if !ValidAddress(peer) || seen[peer] {
			return false
		}
		seen[peer] = true
	}
	return true
}
