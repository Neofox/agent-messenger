//go:build darwin && !ios

package agentclient

import "golang.org/x/sys/unix"

func publishDownload(from, to int, name string) error {
	return unix.RenameatxNp(from, "copy", to, name, unix.RENAME_EXCL)
}
