// Command agent-mcp exposes one enrolled agent to a local MCP host.
package main

import "os"

func main() {
	if !run() {
		os.Stderr.WriteString("agent-mcp unavailable\n")
		os.Exit(1)
	}
}
