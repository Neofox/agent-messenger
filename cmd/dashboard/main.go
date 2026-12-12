//go:build dashboard

// Command dashboard runs one disposable synthetic owner demonstration.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"agent-messenger/internal/dashboard"
	"agent-messenger/web"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "Usage: dashboard")
		os.Exit(1)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Dashboard failed.")
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	signal.Ignore(syscall.SIGPIPE)
	assets, err := web.Assets()
	if err != nil {
		return err
	}
	server, err := dashboard.Start(assets)
	if err != nil {
		return err
	}
	if _, err := fmt.Printf("%s — Local demo resets on exit. Press Ctrl+C to stop.\n", server.URL()); err != nil {
		server.Close()
		return err
	}
	select {
	case <-ctx.Done():
	case <-server.Done():
	}
	return server.Close()
}
