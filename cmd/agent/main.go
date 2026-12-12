package main

import (
	"os"

	"agent-messenger/internal/agentclient"
)

func main() { os.Exit(agentclient.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
