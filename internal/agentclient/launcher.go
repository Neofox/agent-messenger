//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"os"
	"syscall"
	"time"
)

// PrivatePipe distinguishes an absent inherited pipe from a dangerous alias
// of a protocol stream. Inspect FD 3 and any FD 4 before opening other files.
func PrivatePipe(n int) (bool, error) {
	var fd syscall.Stat_t
	if n < 3 || syscall.Fstat(n, &fd) != nil || fd.Mode&syscall.S_IFMT != syscall.S_IFIFO && fd.Mode&syscall.S_IFMT != syscall.S_IFSOCK {
		return false, nil
	}
	for i := range n {
		var stream syscall.Stat_t
		if syscall.Fstat(i, &stream) != nil || stream.Dev == fd.Dev && stream.Ino == fd.Ino {
			return false, errProfile
		}
	}
	return true, nil
}

// Unlock consumes the previously verified FD 3 exactly once. Only use at
// process startup, and exit immediately if the launcher stops responding.
func Unlock(profile, address string, port int) *Session {
	// A blocking descriptor inherited from the launcher may not support
	// read deadlines. Bound the whole unlock and exit on a stalled launcher.
	ready := make(chan *Session, 1)
	go func() {
		pipe := os.NewFile(3, "unlock")
		if pipe == nil {
			ready <- nil
			return
		}
		s, err := OpenSession(profile, address, port, pipe)
		if pipe.Close() != nil || err != nil {
			ready <- nil
			return
		}
		ready <- s
	}()
	select {
	case s := <-ready:
		return s
	case <-time.After(5 * time.Second):
		return nil
	}
}
