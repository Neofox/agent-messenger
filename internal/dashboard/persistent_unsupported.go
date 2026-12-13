//go:build (!linux || android) && (!darwin || ios)

package dashboard

import (
	"errors"
	"io/fs"
)

// StartPersistent refuses to open profiles without the required file locks.
func StartPersistent(fs.FS, string, int, ...string) (*Server, map[string]string, error) {
	return nil, nil, errors.ErrUnsupported
}

// StartPersistentWithGuestProxy requires the same file locks as StartPersistent.
func StartPersistentWithGuestProxy(fs.FS, string, int, string, int, ...string) (*Server, map[string]string, error) {
	return nil, nil, errors.ErrUnsupported
}
