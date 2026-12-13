//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"agent-messenger/internal/identity"
)

var errProfile = errors.New("dashboard profile unavailable")

// StartPersistent serves configured owners from a dedicated private
// directory. Only the operator should see the returned one-time setup codes.
func StartPersistent(assets fs.FS, dir string, port int, handles ...string) (*Server, map[string]string, error) {
	if len(handles) != 0 && !identity.ValidOwners(handles) {
		return nil, nil, ErrOwners
	}
	// Browsers omit :80 from both Host and Origin on HTTP.
	if port == 80 {
		return nil, nil, errors.New("dashboard requires a non-default HTTP port")
	}
	if err := validateAssets(assets); err != nil {
		return nil, nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return nil, nil, errors.New("dashboard listen failed")
	}
	host := "localhost:" + strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	s := &Server{served: make(chan error, 1), done: make(chan struct{})}
	service, err := s.loadProfile(dir, handles)
	if err != nil {
		listener.Close()
		if errors.Is(err, ErrOwners) {
			return nil, nil, errors.Join(ErrOwners, s.Close())
		}
		return nil, nil, errors.Join(errProfile, s.Close())
	}
	a, codes, err := newAccounts(service, host)
	if err != nil {
		listener.Close()
		return nil, nil, errors.Join(errProfile, s.Close())
	}
	s.serve(listener, handler{host: host, assets: assets, service: service, accounts: a})
	return s, codes, nil
}

// Cooperative locks cover directory inspection and initialization, and the
// database inode itself even if renamed. Release only after SQLite closes.
type profile struct {
	dir, db *os.File
	marker  string
}

func (p *profile) Close() error {
	var err error
	if p.db != nil {
		err = p.db.Close()
	}
	if p.dir != nil {
		err = errors.Join(err, p.dir.Close())
	}
	return err
}

func lockFile(f *os.File, mode fs.FileMode) error {
	var err error
	if runtime.GOOS == "darwin" && mode.IsRegular() {
		// Darwin flock conflicts with SQLite's POSIX locks. Lock just
		// byte zero (outside SQLite's lock range) for this descriptor.
		const ofdSetLK = 90 // F_OFD_SETLK in Darwin sys/fcntl.h
		err = syscall.FcntlFlock(f.Fd(), ofdSetLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Len: 1})
	} else {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil || !private(info, mode) {
		return errProfile
	}
	pathInfo, err := os.Lstat(f.Name())
	if err != nil || !os.SameFile(info, pathInfo) {
		return errProfile
	}
	return nil
}

func private(info fs.FileInfo, mode fs.FileMode) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode() == mode && (info.IsDir() || stat.Nlink == 1)
}

func profilePath(dir string) (string, error) {
	if dir == "" {
		return "", errProfile
	}
	for _, part := range strings.Split(dir, "/") {
		if part == ".." {
			return "", errProfile
		}
	}
	path, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	// Darwin's standard temporary roots are system aliases of /private.
	if runtime.GOOS == "darwin" && (strings.HasPrefix(path, "/var/") || strings.HasPrefix(path, "/tmp/")) {
		path = "/private" + path
	}
	parent := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return "", errProfile
	}
	return path, nil
}

const profileVersion = "owner-dashboard-v8\x00"

// Inspect known files before SQLite can create, replay or remove a journal.
// A crash can leave an empty WAL or an existing WAL and its shared index.
func (p *profile) inspect(path string, e fs.DirEntry) error {
	info, err := e.Info()
	if err != nil || !private(info, 0600) {
		return errProfile
	}
	switch e.Name() {
	case "profile":
		if info.Size() != int64(len(profileVersion)+sha256.Size) {
			return errProfile
		}
		data, err := os.ReadFile(filepath.Join(path, e.Name()))
		if err != nil || !strings.HasPrefix(string(data), profileVersion) {
			return errProfile
		}
		p.marker = string(data)
	case "registry.db":
		// Check the header through the locked descriptor below.
	case "registry.db-shm":
		if info.Size()%(32<<10) != 0 {
			return errProfile
		}
	case "registry.db-wal":
		if info.Size() == 0 {
			return nil
		}
		f, err := os.OpenFile(filepath.Join(path, e.Name()), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		return validateWAL(f)
	default:
		return errProfile
	}
	return nil
}

// SQLite can silently discard a damaged WAL suffix during recovery, rolling
// back a committed revocation. Check the journal before SQLite touches it.
// https://sqlite.org/fileformat2.html#walformat (sections 4.1, 4.2 and 4.4)
func validateWAL(r io.Reader) error {
	var h [32]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return errProfile
	}
	be := binary.BigEndian
	magic, pageSize := be.Uint32(h[:4]), be.Uint32(h[8:12])
	if magic&^1 != 0x377f0682 || be.Uint32(h[4:8]) != 3007000 ||
		pageSize < 512 || pageSize > 65536 || pageSize&(pageSize-1) != 0 {
		return errProfile
	}
	var order binary.ByteOrder = binary.LittleEndian
	if magic&1 != 0 {
		order = be
	}
	var a, b uint32
	accumulate := func(data []byte) {
		for len(data) > 0 {
			a += order.Uint32(data[:4]) + b
			b += order.Uint32(data[4:8]) + a
			data = data[8:]
		}
	}
	matches := func(sum []byte) bool { return a == be.Uint32(sum[:4]) && b == be.Uint32(sum[4:8]) }
	accumulate(h[:24])
	if !matches(h[24:]) {
		return errProfile
	}

	frame := make([]byte, 24+pageSize)
	stale := false
	for {
		if _, err := io.ReadFull(r, frame); err == io.EOF {
			return nil
		} else if err != nil {
			return errProfile
		}
		current := be.Uint64(frame[8:16]) == be.Uint64(h[16:24])
		if stale {
			if current {
				return errProfile
			}
			continue
		}
		accumulate(frame[:8])
		accumulate(frame[24:])
		if !current {
			// A reused WAL may end with older frames. Their salts and
			// checksum chain both differ. Salts alone are outside the
			// checksum, so a matching checksum means a damaged salt.
			if matches(frame[16:24]) {
				return errProfile
			}
			stale = true
			continue
		}
		if be.Uint32(frame[:4]) == 0 || !matches(frame[16:24]) {
			return errProfile
		}
	}
}

func (p *profile) lock(path string, initialize bool) (bool, error) {
	if initialize {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return false, err
		}
	}
	var err error
	p.dir, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if !initialize && errors.Is(err, fs.ErrNotExist) {
		return false, ErrOwners
	}
	if err != nil || lockFile(p.dir, fs.ModeDir|0700) != nil {
		return false, errProfile
	}
	entries, err := p.dir.ReadDir(-1)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if err := p.inspect(path, e); err != nil {
			return false, err
		}
	}
	fresh := len(entries) == 0
	flags := os.O_RDWR | syscall.O_NOFOLLOW
	if fresh {
		if !initialize {
			return false, ErrOwners
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if p.marker == "" {
		return false, errProfile
	}
	p.db, err = os.OpenFile(filepath.Join(path, "registry.db"), flags, 0600)
	if err != nil || lockFile(p.db, 0600) != nil {
		return false, errProfile
	}
	if !fresh {
		var header [16]byte
		if _, err := p.db.ReadAt(header[:], 0); err != nil || string(header[:]) != "SQLite format 3\x00" {
			return false, errProfile
		}
	}
	return fresh, nil
}

func (s *Server) loadProfile(dir string, handles []string) (*Service, error) {
	path, err := profilePath(dir)
	if err != nil {
		return nil, err
	}
	p := &profile{}
	s.profile = p
	fresh, err := p.lock(path, len(handles) != 0)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if !fresh {
		// inspect checked the marker's prefix and exact size under lock.
		digest := [sha256.Size]byte([]byte(p.marker[len(profileVersion):]))
		s.registry, err = identity.OpenProfile(p.db.Name(), digest, handles...)
		if errors.Is(err, identity.ErrDenied) {
			return nil, ErrOwners
		}
		if err != nil {
			return nil, err
		}
		return resumeService(ctx, s.registry)
	}
	s.registry, err = identity.Open(p.db.Name())
	if err != nil {
		return nil, err
	}
	service, err := newProfileService(ctx, s.registry, handles...)
	if err != nil {
		return nil, err
	}
	digest, err := s.registry.ProfileDigest(ctx)
	if err != nil {
		return nil, err
	}
	name := filepath.Join(path, "profile")
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	_, err = f.WriteString(profileVersion + string(digest[:]))
	return service, errors.Join(err, f.Close())
}
