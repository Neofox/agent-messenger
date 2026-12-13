//go:build linux && !android

package agentclient

import "golang.org/x/sys/unix"

func publishDownload(from, to int, name string) error {
	return unix.Renameat2(from, "copy", to, name, unix.RENAME_NOREPLACE)
}
