// Command identities exercises two synthetic owners in a disposable local registry.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"agent-messenger/internal/identity"
)

var errDemo = errors.New("identity demonstration failed")

const report = `Jerome approved @jerome/muse.
Sean approved @sean/muse.
The pending third agent could not read, send or listen.
The registry denied invitation replay and cross-owner approval.
Jerome rotated the read key. Only the replacement worked for read access.
Jerome revoked send access. Listen access still worked.
Jerome permanently disabled @jerome/muse.
After reopen, @jerome/muse stayed disabled and @sean/muse retained all three scopes.
Jerome's audit contained nine events, including read rotation, send revocation and disablement.
Sean's audit contained four events for owner creation and Muse enrollment.
Cleanup complete.
`

func main() {
	signal.Ignore(syscall.SIGPIPE)
	if len(os.Args) == 1 && run(os.Stdout) == nil {
		return
	}
	fmt.Fprintln(os.Stderr, errDemo)
	os.Exit(1)
}

func run(out io.Writer) error {
	dir, err := os.MkdirTemp("", "identity-demo-")
	if err != nil {
		return errDemo
	}

	ctx := context.Background()
	path := filepath.Join(dir, "registry.db")
	var demo scenario
	ok := withRegistry(path, func(r *identity.Registry) bool { return demo.enroll(ctx, r) }) &&
		withRegistry(path, func(r *identity.Registry) bool { return demo.verifyReopen(ctx, r) })
	if err := os.RemoveAll(dir); err != nil || !ok {
		return errDemo
	}

	n, err := io.WriteString(out, report)
	if err != nil || n != len(report) {
		return errDemo
	}
	return nil
}

func withRegistry(path string, exercise func(*identity.Registry) bool) bool {
	r, err := identity.Open(path)
	if err != nil {
		return false
	}
	ok := exercise(r)
	return r.Close() == nil && ok
}
