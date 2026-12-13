//go:build dashboard

// Command dashboard runs a disposable demo or persistent local owner dashboard.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"agent-messenger/internal/dashboard"
	"agent-messenger/web"
)

var errUsage = errors.New("Usage: dashboard [-data DIR [-owners NAME[,NAME...]] [-port PORT] [-guest-origin HTTPS_ORIGIN -guest-port PORT]]")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	signal.Ignore(syscall.SIGPIPE)
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprintln(os.Stderr, errUsage)
		} else if errors.Is(err, dashboard.ErrOwners) {
			fmt.Fprintln(os.Stderr, dashboard.ErrOwners)
		} else if errors.Is(err, errors.ErrUnsupported) {
			fmt.Fprintln(os.Stderr, "Persistent owner profiles require Linux or macOS.")
		} else {
			fmt.Fprintln(os.Stderr, "Dashboard failed.")
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var handles []string
	flags.Func("owners", "comma-separated owner handles for a new profile", func(value string) error {
		if handles != nil || value == "" {
			return errUsage
		}
		handles = strings.Split(value, ",")
		return nil
	})
	dir := flags.String("data", "", "private owner directory")
	port := flags.Int("port", 7373, "localhost port (0 selects an available port)")
	var guestOrigin string
	var guestPort int
	flags.Func("guest-origin", "canonical HTTPS origin of the guest proxy", func(value string) error {
		if guestOrigin != "" || value == "" {
			return errUsage
		}
		guestOrigin = value
		return nil
	})
	flags.Func("guest-port", "IPv4 loopback port for the guest proxy", func(value string) error {
		n, err := strconv.Atoi(value)
		if guestPort != 0 || err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != value {
			return errUsage
		}
		guestPort = n
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 || len(args) > 0 && *dir == "" ||
		(guestOrigin == "") != (guestPort == 0) {
		return errUsage
	}
	assets, err := web.Assets()
	if err != nil {
		return err
	}
	var server *dashboard.Server
	var codes map[string]string
	if *dir == "" {
		server, err = dashboard.Start(assets)
	} else if guestOrigin != "" {
		server, codes, err = dashboard.StartPersistentWithGuestProxy(assets, *dir, *port, guestOrigin, guestPort, handles...)
	} else {
		server, codes, err = dashboard.StartPersistent(assets, *dir, *port, handles...)
	}
	if err != nil {
		return err
	}
	if err := announce(out, server.URL(), codes); err != nil {
		server.Close()
		return err
	}
	clear(codes)
	select {
	case <-ctx.Done():
	case <-server.Done():
	}
	return server.Close()
}

func announce(out io.Writer, url string, codes map[string]string) error {
	if codes == nil {
		_, err := fmt.Fprintf(out, "%s — Local demo resets on exit. Press Ctrl+C to stop.\n", url)
		return err
	}
	if _, err := fmt.Fprintln(out, url); err != nil {
		return err
	}
	for _, owner := range slices.Sorted(maps.Keys(codes)) {
		if _, err := fmt.Fprintln(out, "Setup", owner, codes[owner]); err != nil {
			return err
		}
	}
	return nil
}
