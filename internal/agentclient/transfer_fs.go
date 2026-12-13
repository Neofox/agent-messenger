//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"agent-messenger/internal/sharing"

	"golang.org/x/sys/unix"
)

// Open only one component at a time. O_NOFOLLOW on the final path alone
// would still allow a link in the parent chain.
func openTransferEntry(dir *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, errInput
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
}

func transferParent(path string) (*os.File, string, error) {
	for part := range strings.SplitSeq(path, "/") {
		if part == ".." {
			return nil, "", errInput
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil || !sharing.ValidName(filepath.Base(path)) {
		return nil, "", errInput
	}
	if runtime.GOOS == "darwin" && (strings.HasPrefix(abs, "/tmp/") || strings.HasPrefix(abs, "/var/")) {
		abs = "/private" + abs
	}
	dir, err := os.Open("/")
	if err != nil {
		return nil, "", errUnavailable
	}
	for part := range strings.SplitSeq(filepath.Dir(abs), "/") {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, ".") {
			dir.Close()
			return nil, "", errInput
		}
		next, err := openTransferEntry(dir, part, unix.O_DIRECTORY)
		dir.Close()
		if err != nil {
			return nil, "", errInput
		}
		dir = next
		var marker unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), "registry.db", &marker, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
			dir.Close()
			return nil, "", errInput
		}
	}
	return dir, filepath.Base(abs), nil
}

type sourceTree struct {
	profile   os.FileInfo
	remaining int64
	files     []sharing.File
}

func captureSource(source, profile string) (kind, name string, files []sharing.File, err error) {
	parent, name, err := transferParent(source)
	if err != nil {
		return "", "", nil, err
	}
	defer parent.Close()
	info, err := os.Lstat(profile)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", nil, errInput
	}
	tree := sourceTree{profile: info, remaining: sharing.MaxBytes}
	kind, err = tree.capture(parent, name, "")
	if err != nil || kind == "file" && strings.HasSuffix(source, "/") {
		return "", "", nil, errInput
	}
	slices.SortFunc(tree.files, func(a, b sharing.File) int { return strings.Compare(a.Path, b.Path) })
	if !sharing.ValidFiles(tree.files) {
		return "", "", nil, errInput
	}
	return kind, name, tree.files, nil
}

func (s *sourceTree) capture(parent *os.File, name, path string) (string, error) {
	var before unix.Stat_t
	if unix.Fstatat(int(parent.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		before.Mode&unix.S_IFMT != unix.S_IFDIR && before.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", errInput
	}
	f, err := openTransferEntry(parent, name, 0)
	if err != nil {
		return "", errInput
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", errInput
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Dev != before.Dev || stat.Ino != before.Ino || os.SameFile(info, s.profile) {
		return "", errInput
	}
	if info.IsDir() {
		for {
			names, err := f.Readdirnames(32)
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", errInput
			}
			for _, child := range names {
				rel := filepath.Join(path, child)
				if !sharing.ValidPath(rel) {
					return "", errInput
				}
				if _, err := s.capture(f, child, rel); err != nil {
					return "", errInput
				}
			}
		}
		return "folder", nil
	}
	if !info.Mode().IsRegular() || stat.Nlink != 1 || len(s.files) >= sharing.MaxFiles || info.Size() > s.remaining {
		return "", errInput
	}
	data, err := io.ReadAll(io.LimitReader(f, s.remaining+1))
	if err != nil || int64(len(data)) != info.Size() {
		return "", errInput
	}
	// A second terminal's encrypted profile can be named without .age.
	// Refuse the passphrase-encrypted age format even after a rename.
	if bytes.HasPrefix(data, []byte("age-encryption.org/v1\n-> scrypt ")) {
		return "", errInput
	}
	if path == "" {
		path = name
	}
	s.remaining -= int64(len(data))
	s.files = append(s.files, sharing.File{Path: path, Data: data})
	return "file", nil
}

func saveDownload(dest, profile, kind string, files []sharing.File) error {
	if !sharing.ValidFiles(files) || (kind != "folder" && (kind != "file" || len(files) != 1)) ||
		dest == profile || kind == "file" && strings.HasSuffix(dest, "/") {
		return errInput
	}
	dir, name, err := transferParent(dest)
	if err != nil {
		return err
	}
	defer dir.Close()

	// Stage privately in the destination filesystem. An exclusive rename
	// publishes a complete snapshot without replacing even an empty folder.
	tmp := ".agent-download-" + rand.Text()
	if unix.Mkdirat(int(dir.Fd()), tmp, 0700) != nil {
		return errUnavailable
	}
	defer unix.Unlinkat(int(dir.Fd()), tmp, unix.AT_REMOVEDIR)
	stageDir, err := openTransferEntry(dir, tmp, unix.O_DIRECTORY)
	if err != nil {
		return errUnavailable
	}
	defer stageDir.Close()
	stage, err := os.OpenRoot(stageDir.Name())
	if err != nil {
		return errUnavailable
	}
	defer stage.Close()
	// os.OpenRoot takes a path. Check that it pinned the same private
	// directory as our no-follow descriptor before writing or cleaning up.
	before, err := stageDir.Stat()
	opened, statErr := stage.Stat(".")
	if err != nil || statErr != nil || !private(before, os.ModeDir|0700) || !os.SameFile(before, opened) {
		return errUnavailable
	}
	if kind == "folder" {
		if stage.Mkdir("copy", 0700) != nil {
			return errUnavailable
		}
		defer stage.RemoveAll("copy")
	}
	for _, file := range files {
		path := "copy"
		if kind == "folder" {
			path = filepath.Join(path, file.Path)
			if err := stage.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return errUnavailable
			}
		}
		f, err := stage.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errUnavailable
		}
		if kind == "file" {
			defer stage.Remove("copy")
		}
		_, writeErr := f.Write(file.Data)
		if writeErr == nil {
			writeErr = f.Sync()
		}
		if f.Close() != nil || writeErr != nil {
			return errUnavailable
		}
	}
	if err := publishDownload(int(stageDir.Fd()), int(dir.Fd()), name); err != nil {
		return errUnavailable
	}
	return nil
}
