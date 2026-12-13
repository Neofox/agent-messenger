package clientapi

import (
	"encoding/base64"
	"strings"
	"testing"
)

// The final symbol must have zero unused bits for both sizes.
func TestCanonicalEncoding(t *testing.T) {
	encoding := base64.RawURLEncoding.Strict()
	for size, valid := range map[int]func(string) bool{16: ValidID, 32: ValidToken} {
		prefix := strings.Repeat("A", encoding.EncodedLen(size)-1)
		for last := range 128 {
			value := prefix + string(rune(last))
			decoded, err := encoding.DecodeString(value)
			if valid(value) != (err == nil && len(decoded) == size) {
				t.Fatalf("%d bytes, unexpected validation for suffix %q", size, rune(last))
			}
		}
	}
}

func TestAddressHandles(t *testing.T) {
	for _, handle := range []string{"a", "rhea-2", "test_one", strings.Repeat("x", 32)} {
		if !ValidAddress("@" + handle + "/dev") {
			t.Error("rejected valid owner", handle)
		}
	}
	for _, handle := range []string{"", "a/b", "A", "1a", "a\n", "a.b", strings.Repeat("x", 33)} {
		if ValidAddress("@" + handle + "/dev") {
			t.Error("accepted invalid owner", handle)
		}
	}
}
