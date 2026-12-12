// Package clientid defines the public identity shared by the registry and terminal.
package clientid

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
)

// Digests holds canonical unpadded base64url SHA-256 digests of the initial keys.
type Digests struct {
	Read, Send, Listen string
}

var invalid = errors.New("invalid client digests")

// ID binds the initial grants in read, send, listen order. Rotation leaves it unchanged.
func (d Digests) ID() (string, error) {
	if d.Read == d.Send || d.Read == d.Listen || d.Send == d.Listen {
		return "", invalid
	}
	h := sha256.New()
	encoding := base64.RawURLEncoding.Strict()
	for _, s := range []string{d.Read, d.Send, d.Listen} {
		if len(s) != encoding.EncodedLen(sha256.Size) {
			return "", invalid
		}
		b, err := encoding.DecodeString(s)
		if err != nil || len(b) != sha256.Size {
			return "", invalid
		}
		h.Write(b)
	}
	return "cli_" + hex.EncodeToString(h.Sum(nil)), nil
}

var format = regexp.MustCompile(`^cli_[0-9a-f]{64}$`)

// Valid reports whether id has the exact public client ID format.
func Valid(id string) bool { return format.MatchString(id) }
