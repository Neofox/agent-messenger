package clientid

import (
	"strings"
	"testing"
)

func TestID(t *testing.T) {
	// Three consecutive blocks of 32 bytes from 0x00 through 0x5f.
	const read = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	const send = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8"
	const listen = "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8"
	const want = "cli_08359b108fa567f5dcf319fa3434da6abbc1d595f426372666447f09cc5a87dc"
	if id, err := (Digests{read, send, listen}).ID(); err != nil || id != want || !Valid(id) {
		t.Fatal("identity must bind the raw digests in scope order")
	}
	for _, invalid := range []string{"", want[:67], want + "a", want + "\n", "CLI_" + want[4:], "cli_" + strings.ToUpper(want[4:]), want[:67] + "g"} {
		if Valid(invalid) {
			t.Fatal("accepted malformed client ID")
		}
	}
	for _, invalid := range []Digests{
		{read, read, listen}, {read, send, read}, {read, send, send},
		{"", send, listen}, {read, send[:42], listen}, {read, send, listen + "="},
		{read + "\n", send, listen}, {read, send, listen[:42] + "9"}, {read, "+" + send[1:], listen},
	} {
		if id, err := invalid.ID(); err == nil || id != "" {
			t.Fatal("accepted repeated or noncanonical digest")
		}
	}
}
