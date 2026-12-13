//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"filippo.io/age"
)

const maxFile = 8192

// Lock the directory across unlock, verification and publication. A file
// lock alone would not cover a concurrent rename of the encrypted profile.
type store struct {
	root     *os.Root
	dir      *os.File
	name     string
	original os.FileInfo
}

func (s *store) Close() {
	s.dir.Close()
	s.root.Close()
}

func private(info os.FileInfo, mode os.FileMode) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode() == mode && (info.IsDir() || stat.Nlink == 1 && info.Size() <= maxFile)
}

func openStore(path string) (*store, error) {
	return openStoreWithLock(path, syscall.LOCK_EX)
}

func openStoreWithLock(path string, lock int) (*store, error) {
	name := filepath.Base(path)
	if path == "" || strings.HasSuffix(path, "/") || strings.Contains("/"+path+"/", "/../") || name == "." || strings.EqualFold(name, "registry.db") {
		return nil, errProfile
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errProfile
	}
	if runtime.GOOS == "darwin" && (strings.HasPrefix(abs, "/tmp/") || strings.HasPrefix(abs, "/var/")) {
		abs = "/private" + abs
	}
	parent := filepath.Dir(abs)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return nil, errProfile
	}
	// Refuse an existing dashboard tree even when its server is offline.
	for dir := parent; dir != "/"; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, "registry.db")); !errors.Is(err, os.ErrNotExist) {
			return nil, errProfile
		}
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, errProfile
	}
	dir, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, errProfile
	}
	s := &store{root: root, dir: dir, name: name}
	info, err := dir.Stat()
	if err != nil || !private(info, os.ModeDir|0700) || syscall.Flock(int(dir.Fd()), lock|syscall.LOCK_NB) != nil {
		s.Close()
		return nil, errProfile
	}
	s.original, err = root.Lstat(s.name)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || !private(s.original, 0600)) {
		s.Close()
		return nil, errProfile
	}
	return s, nil
}

func (s *store) load(pass string, port int) (profile, error) {
	f, err := s.root.OpenFile(s.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return profile{}, errProfile
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !private(info, 0600) || !os.SameFile(info, s.original) {
		return profile{}, errProfile
	}
	key, err := age.NewScryptIdentity(pass)
	if err != nil {
		return profile{}, errProfile
	}
	key.SetMaxWorkFactor(18)
	plain, err := age.Decrypt(io.LimitReader(f, maxFile), key)
	if err != nil {
		return profile{}, errProfile
	}
	data, err := io.ReadAll(plain)
	if err != nil {
		return profile{}, errProfile
	}
	return decodeProfile(data, port)
}

func encrypt(f *os.File, p profile, pass string) error {
	recipient, err := age.NewScryptRecipient(pass)
	if err != nil {
		return err
	}
	w, err := age.Encrypt(f, recipient)
	if err != nil {
		return err
	}
	if err = json.MarshalWrite(w, p); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	return f.Sync()
}

func (s *store) save(p profile, pass string) error {
	tmp := ".agent-" + rand.Text()
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errProfile
	}
	defer s.root.Remove(tmp)
	writeErr := encrypt(f, p, pass)
	staged, statErr := f.Stat()
	if f.Close() != nil || writeErr != nil || statErr != nil || !private(staged, 0600) {
		return errProfile
	}
	if s.original == nil {
		// Link, unlike rename, cannot overwrite an existing enrollment.
		if s.root.Link(tmp, s.name) != nil || s.root.Remove(tmp) != nil {
			return errProfile
		}
	} else {
		now, err := s.root.Lstat(s.name)
		if err != nil || !private(now, 0600) || !os.SameFile(s.original, now) || s.root.Rename(tmp, s.name) != nil {
			return errProfile
		}
	}
	return s.dir.Sync()
}
