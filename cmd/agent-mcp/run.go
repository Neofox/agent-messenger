//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"context"
	"flag"
	"io"
	"os"
	"strconv"
	"syscall"
	"time"

	"agent-messenger/internal/agentclient"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func run() bool {
	flags := flag.NewFlagSet("agent-mcp", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var profile, address, port string
	for name, target := range map[string]*string{"profile": &profile, "address": &address, "port": &port} {
		flags.Func(name, "", func(value string) error {
			if value == "" || *target != "" {
				return flag.ErrHelp
			}
			*target = value
			return nil
		})
	}
	if flags.Parse(os.Args[1:]) != nil || flags.NArg() != 0 || profile == "" || address == "" {
		return false
	}
	if port == "" {
		port = "7373"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return false
	}

	// A missing FD can be reused by the runtime (e.g. for kqueue).
	// Never take ownership of it or read a duplicate of a protocol stream.
	var fd syscall.Stat_t
	if syscall.Fstat(3, &fd) != nil || fd.Mode&syscall.S_IFMT != syscall.S_IFIFO && fd.Mode&syscall.S_IFMT != syscall.S_IFSOCK {
		return false
	}
	for i := range 3 {
		var stream syscall.Stat_t
		if syscall.Fstat(i, &stream) != nil || stream.Dev == fd.Dev && stream.Ino == fd.Ino {
			return false
		}
	}

	// A blocking descriptor inherited from the launcher may not support
	// read deadlines. Bound the whole unlock and exit on a stalled launcher.
	ready := make(chan *agentclient.Session, 1)
	go func() {
		pipe := os.NewFile(3, "unlock")
		if pipe == nil {
			ready <- nil
			return
		}
		s, err := agentclient.OpenSession(profile, address, int(n), pipe)
		if pipe.Close() != nil || err != nil {
			ready <- nil
			return
		}
		ready <- s
	}()
	select {
	case s := <-ready:
		if s == nil {
			return false
		}
		transport := &mcp.IOTransport{Reader: input(os.Stdin), Writer: publicOutput{os.Stdout}, MaxLineLength: frameLimit}
		return server(s).Run(context.Background(), transport) == nil
	case <-time.After(5 * time.Second):
		return false
	}
}
