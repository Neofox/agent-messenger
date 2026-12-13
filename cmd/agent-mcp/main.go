// Command agent-mcp exposes one enrolled agent to a local MCP host.
package main

import (
	"os"
	"time"
)

func main() {
	if !run() {
		// The host may also have stopped draining stderr.
		time.AfterFunc(250*time.Millisecond, func() { os.Exit(1) })
		os.Stderr.WriteString("agent-mcp unavailable\n")
		os.Exit(1)
	}
}
