//go:build (!linux && !darwin) || android || ios

package agentclient

import (
	"io"
	"os"
)

// Run refuses clients on platforms without the profile ownership and locking checks.
func Run(_ []string, _ *os.File, out, _ io.Writer) int {
	io.WriteString(out, "{\"error\":\"unsupported platform\"}\n")
	return 1
}
