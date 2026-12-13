//go:build (linux && !android) || (darwin && !ios)

package dashboard

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"agent-messenger/internal/identity"
)

func openPersistent(t *testing.T, dir string) (*Server, map[string]string) {
	t.Helper()
	s, codes, err := StartPersistent(demoAssets(), dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, codes
}

func rejectPersistent(t *testing.T, dir string, port int) {
	t.Helper()
	s, codes, err := StartPersistent(demoAssets(), dir, port)
	if s != nil {
		s.Close()
	}
	if s != nil || codes != nil || err == nil || dir != "" && strings.Contains(err.Error(), dir) {
		t.Fatal("unsafe startup or unsanitized failure")
	}
}

func TestPersistentServiceCannotAuthor(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	for range 2 {
		server, _ := openPersistent(t, dir)
		service := server.http.Handler.(handler).service
		applyOwner(t, service, "alex", Action{Kind: "request", AgentID: service.muses["alex"].id, Key: noteKey, Body: "fixture"}, ErrInvalidAction)
		if server.Close() != nil {
			t.Fatal("close profile")
		}
	}
}

func seedMuseThread(t *testing.T, s *Service) string {
	t.Helper()
	thread, err := s.registry.RequestPair(t.Context(), s.tokens["alex"], s.muses["alex"].sendKey, s.muses["sam"].id, noteKey, "synthetic")
	if err != nil {
		t.Fatal("legacy Muse fixture failed")
	}
	return thread
}

func TestPersistentRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile ?#%")
	s, codes := openPersistent(t, dir)
	if len(codes) != 2 || len(codes["alex"]) != 43 || len(codes["sam"]) != 43 || codes["alex"] == codes["sam"] {
		t.Fatal("missing independent setup codes")
	}
	if !strings.HasPrefix(s.URL(), "http://localhost:") {
		t.Fatal("invalid account origin")
	}
	exchange(t, request(t, s, "GET", alexPath, ""), 401)
	r := request(t, s, "GET", sessionPath, "")
	r.Host = "127.0.0.1:" + r.URL.Port()
	exchange(t, r, 403)

	digest := sha256.Sum256([]byte("synthetic"))
	session, err := s.registry.CommitPasskey(t.Context(), identity.PasskeyUpdate{
		Handle: "alex", Kind: "setup", CredentialID: []byte("test"), CredentialJSON: []byte("{}"), NextRecoveryDigest: digest[:],
	})
	if err != nil {
		t.Fatal(err)
	}
	service := s.http.Handler.(handler).service
	alex := findAgent(t, readOwner(t, service, "alex"), "muse").ID
	sam := findAgent(t, readOwner(t, service, "sam"), "muse").ID
	thread := seedMuseThread(t, service)
	restart := func() {
		t.Helper()
		before := []Snapshot{readOwner(t, service, "alex"), readOwner(t, service, "sam")}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		old := codes["sam"]
		s, codes = openPersistent(t, dir)
		if len(codes) != 1 || codes["sam"] == "" || codes["sam"] == old {
			t.Fatal("wrong setup grants on restart")
		}
		service = s.http.Handler.(handler).service
		for _, snap := range before {
			if !reflect.DeepEqual(snap, readOwner(t, service, snap.Owner)) {
				t.Fatal("restart changed owner state")
			}
		}
		r := request(t, s, "GET", alexPath, "")
		r.AddCookie(&http.Cookie{Name: "__Host-session-" + r.URL.Port(), Value: session.Token})
		r.Header.Set("X-Owner-Session", session.ID)
		// The client list must remain present and empty in this seeded profile.
		var got Snapshot
		dec := json.NewDecoder(bytes.NewReader(exchange(t, r, 200)))
		dec.DisallowUnknownFields()
		if dec.Decode(&got) != nil || got.Clients == nil || len(got.Clients) != 0 {
			t.Fatal("invalid persistent snapshot")
		}
		if !reflect.DeepEqual(before[0], got) {
			t.Fatal("session lost or changed on restart")
		}
		got.Clients = nil // Check the remaining demo fields and credential boundary.
		checkSnapshotJSON(t, service, got)
	}
	restart()
	applyOwner(t, service, "sam", Action{Kind: "accept", ThreadID: thread}, nil)
	send := Action{Kind: "send", ThreadID: thread, Key: replyKey, Body: "reply"}
	applyOwner(t, service, "sam", send, ErrInvalidAction)
	if _, err := s.registry.SendDirect(t.Context(), service.muses["sam"].sendKey, thread, send.Key, send.Body, ""); err != nil {
		t.Fatal("legacy Muse reply failed")
	}
	applyOwner(t, service, "alex", Action{Kind: "revoke", AgentID: alex, Scope: "send"}, nil)
	restart()
	send.Key = "aad1030f-cb0c-4720-8c47-a2f8ad4bfbed"
	if _, err := s.registry.SendDirect(t.Context(), service.muses["alex"].sendKey, thread, send.Key, send.Body, ""); err != identity.ErrDenied {
		t.Fatal("revoked Muse retained access")
	}
	applyOwner(t, service, "sam", send, ErrInvalidAction)
	if _, err := s.registry.SendDirect(t.Context(), service.muses["sam"].sendKey, thread, send.Key, send.Body, ""); err != nil {
		t.Fatal("legacy Muse reply failed")
	}
	applyOwner(t, service, "sam", Action{Kind: "disable", AgentID: sam}, nil)
	restart()
	if service.muses["alex"].sendKey != "" || service.muses["sam"].sendKey != "" {
		t.Fatal("restart restored send access")
	}
}

func TestPersistentLock(t *testing.T) {
	if dir := os.Getenv("DASHBOARD_TEST_CHILD_DIR"); dir != "" {
		rejectPersistent(t, dir, 0)
		return
	}
	dir := filepath.Join(t.TempDir(), "profile")
	s, _ := openPersistent(t, dir)
	rejectPersistent(t, dir, 0)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPersistentLock$")
	cmd.Env = append(os.Environ(), "DASHBOARD_TEST_CHILD_DIR="+dir)
	if err := cmd.Run(); err != nil {
		t.Fatal("second process was not excluded", err)
	}
	f, err := os.Open(filepath.Join(dir, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatal("registry itself is not locked", err)
	}
	readOwner(t, s.http.Handler.(handler).service, "alex")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	rejectPersistent(t, dir, 0)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	openPersistent(t, dir)
}

func TestPersistentFailedBind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	rejectPersistent(t, dir, ln.Addr().(*net.TCPAddr).Port)
	rejectPersistent(t, dir, 80)
	rejectPersistent(t, dir, -1)
	rejectPersistent(t, dir, 65536)
	if s, codes, err := StartPersistent(nil, dir, 0); err == nil || s != nil || codes != nil {
		t.Fatal("started without assets")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed startup created a profile")
	}
}

func TestPersistentPrivateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	s, _ := openPersistent(t, dir)
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatal("unsafe profile file", file.Name())
		}
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("unsafe profile directory")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "registry.db")); err != nil {
		t.Fatal("persistent registry removed")
	}
}

func TestPersistentRejectsUnsafePaths(t *testing.T) {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"unrelated", "public", "directory-link", "parent-link", "database-link", "database-hardlink", "public-database", "wal-link", "missing-db", "missing-marker", "damaged-marker", "damaged-db", "different-db", "different-muse", "garbage-wal", "garbage-shm"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "profile")
			db := filepath.Join(dir, "registry.db")
			marker := filepath.Join(dir, "profile")
			target := filepath.Join(root, "other")
			must(t, os.WriteFile(target, []byte("untouched"), 0600))
			s, _ := openPersistent(t, dir)
			must(t, s.Close())
			switch name {
			case "unrelated":
				must(t, os.WriteFile(filepath.Join(dir, "extra"), nil, 0600))
			case "public":
				must(t, os.Chmod(dir, 0755))
			case "directory-link":
				link := filepath.Join(root, "link")
				must(t, os.Symlink(dir, link))
				dir = link
			case "parent-link":
				link := filepath.Join(root, "link")
				must(t, os.Symlink(root, link))
				dir = filepath.Join(link, "profile")
			case "database-link", "database-hardlink":
				must(t, os.Rename(db, filepath.Join(root, "real")))
				if name == "database-link" {
					must(t, os.Symlink(filepath.Join(root, "real"), db))
				} else {
					must(t, os.Link(filepath.Join(root, "real"), db))
				}
			case "public-database":
				must(t, os.Chmod(db, 0644))
			case "wal-link":
				must(t, os.Symlink(target, db+"-wal"))
			case "missing-db":
				must(t, os.Remove(db))
			case "missing-marker":
				must(t, os.Remove(marker))
			case "damaged-marker":
				must(t, os.WriteFile(marker, []byte("broken"), 0600))
			case "damaged-db":
				must(t, os.WriteFile(db, []byte("broken"), 0600))
			case "garbage-wal", "garbage-shm":
				target = db + "-" + strings.TrimPrefix(name, "garbage-")
				must(t, os.WriteFile(target, []byte("untouched"), 0600))
			case "different-muse":
				conn, err := sql.Open("sqlite", db)
				must(t, err)
				_, err = conn.Exec(`UPDATE agents SET name='former' WHERE id=(SELECT muse_id FROM owner_accounts WHERE handle='alex');
					UPDATE agents SET name='muse' WHERE name='codex';
					UPDATE owner_accounts SET muse_id=(SELECT id FROM agents WHERE name='muse' AND owner_id=owner_accounts.owner_id) WHERE handle='alex';`)
				must(t, err)
				must(t, conn.Close())
			case "different-db":
				other := filepath.Join(root, "second")
				second, _ := openPersistent(t, other)
				must(t, second.Close())
				must(t, os.Rename(filepath.Join(other, "registry.db"), db))
			}
			before, err := os.ReadFile(db)
			rejectPersistent(t, dir, 0)
			if after, afterErr := os.ReadFile(db); !bytes.Equal(after, before) || (err == nil) != (afterErr == nil) {
				t.Fatal("failed start modified database")
			}
			if after, err := os.ReadFile(target); err != nil || string(after) != "untouched" {
				t.Fatal("modified symlink target")
			}
		})
	}
}

// The helper exits without Close to leave SQLite's actual WAL on disk.
func TestPersistentAfterInterruption(t *testing.T) {
	if dir := os.Getenv("DASHBOARD_INTERRUPTION_TEST_DIR"); dir != "" {
		s, _, err := StartPersistent(demoAssets(), dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		service := s.http.Handler.(handler).service
		if os.Getenv("DASHBOARD_TEST_WAL_RESET") == "yes" {
			// Force an actual checkpoint and leave old frames beyond the
			// next shorter transaction, exactly as SQLite does on WAL reuse.
			db, err := sql.Open("sqlite", filepath.Join(dir, "registry.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var busy, frames, checkpointed int
			if err := db.QueryRow("PRAGMA wal_checkpoint(RESTART)").Scan(&busy, &frames, &checkpointed); err != nil || busy != 0 || frames != checkpointed {
				t.Fatal("checkpoint failed")
			}
		}
		applyOwner(t, service, "alex", Action{Kind: "revoke", AgentID: service.muses["alex"].id, Scope: "send"}, nil)
		return
	}
	dir := interruptedRevocation(t, false, false)
	checkRevocation(t, dir)
}

func interruptedRevocation(t *testing.T, clean, reset bool) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "profile")
	if clean {
		s, _ := openPersistent(t, dir)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPersistentAfterInterruption$")
	cmd.Env = append(os.Environ(), "DASHBOARD_INTERRUPTION_TEST_DIR="+dir)
	if reset {
		cmd.Env = append(cmd.Env, "DASHBOARD_TEST_WAL_RESET=yes")
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "registry.db-wal")); err != nil || info.Size() == 0 {
		t.Fatal("expected WAL after interruption")
	}
	return dir
}

func checkRevocation(t *testing.T, dir string) {
	t.Helper()
	s, _ := openPersistent(t, dir)
	service := s.http.Handler.(handler).service
	if findAgent(t, readOwner(t, service, "alex"), "muse").Send || service.muses["alex"].sendKey != "" {
		t.Fatal("interrupted shutdown lost revocation")
	}
}

func TestPersistentReusedWAL(t *testing.T) {
	dir := interruptedRevocation(t, false, true)
	wal, err := os.ReadFile(filepath.Join(dir, "registry.db-wal"))
	if err != nil {
		t.Fatal(err)
	}
	frameSize := 24 + int(binary.BigEndian.Uint32(wal[8:12]))
	if bytes.Equal(wal[16:24], wal[len(wal)-frameSize+8:len(wal)-frameSize+16]) {
		t.Fatal("expected stale frames after checkpoint")
	}
	checkRevocation(t, dir)
}

func TestPersistentDamagedWAL(t *testing.T) {
	for _, damage := range []string{"header-checksum", "first-salt", "frame-checksum", "last-page", "last-salt"} {
		t.Run(damage, func(t *testing.T) {
			dir := interruptedRevocation(t, true, false)
			db := filepath.Join(dir, "registry.db")
			base, err := os.ReadFile(db)
			if err != nil {
				t.Fatal(err)
			}
			wal, err := os.ReadFile(db + "-wal")
			if err != nil {
				t.Fatal(err)
			}
			switch damage {
			case "header-checksum":
				wal[24] ^= 1
			case "first-salt":
				wal[32+8] ^= 1
			case "frame-checksum":
				wal[32+16] ^= 1
			case "last-page":
				wal[len(wal)-1] ^= 1
			case "last-salt":
				wal[len(wal)-24-int(binary.BigEndian.Uint32(wal[8:12]))+8] ^= 1
			}
			if err := os.WriteFile(db+"-wal", wal, 0600); err != nil {
				t.Fatal(err)
			}
			rejectPersistent(t, dir, 0)
			for path, before := range map[string][]byte{db: base, db + "-wal": wal} {
				if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
					t.Fatal("failed startup changed storage")
				}
			}
		})
	}
}

// Keep account and message data, removing only the additions after each version.
const linkRegistry = "DROP VIEW live_pairs; DROP VIEW live_routes; DROP VIEW approved_terminals; DROP TABLE terminal_projects; DROP TABLE projects; DROP INDEX agent_owner; PRAGMA user_version = 2;"
const readRegistry = linkRegistry + "DROP VIEW verified_pairs; DROP VIEW pair_endpoints; DROP TABLE client_links; PRAGMA user_version = 1;"
const legacyRegistry = readRegistry + "DROP TABLE IF EXISTS owner_reads; DROP TABLE IF EXISTS client_acks; PRAGMA user_version = 0;"

func editRegistry(t *testing.T, dir, statements string) int {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if statements != "" {
		if _, err := db.Exec(statements); err != nil {
			t.Fatal(err)
		}
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func TestPersistentUpgrade(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	s, _ := openPersistent(t, dir)
	service := s.http.Handler.(handler).service
	thread := seedMuseThread(t, service)
	applyOwner(t, service, "sam", Action{Kind: "accept", ThreadID: thread}, nil)
	before := readOwner(t, service, "sam")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if version := editRegistry(t, dir, ""); version != 3 {
		t.Errorf("new registry version = %d, want 3", version)
	}
	editRegistry(t, dir, legacyRegistry)
	for i, want := range []int{1, 0, 0} {
		if i == 1 {
			editRegistry(t, dir, readRegistry)
		}
		s, _ = openPersistent(t, dir)
		service = s.http.Handler.(handler).service
		got := readOwner(t, service, "sam")
		if !reflect.DeepEqual(before.Thread.Messages, got.Thread.Messages) || !reflect.DeepEqual(before.Events, got.Events) {
			t.Fatal("upgrade changed owner history")
		}
		ctx := t.Context()
		token := service.tokens["sam"]
		view, err := s.registry.Conversation(ctx, token, service.muses["sam"].id, service.muses["alex"].id)
		if err != nil || view.OwnerUnread != want || len(view.Messages) != 1 || view.AgentUnread != 0 {
			t.Fatal("upgrade lost unread state", err)
		}
		if err := s.registry.MarkOwnerRead(ctx, token, view.ID, view.Messages[0].ID); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if version := editRegistry(t, dir, ""); version != 3 {
			t.Fatalf("reopened registry version = %d, want 3", version)
		}
	}
}

func TestPersistentUpgradeRefusesDamage(t *testing.T) {
	for name, statements := range map[string]string{
		"unknown":                "PRAGMA user_version = 4",
		"v1 with link table":     "PRAGMA user_version = 1",
		"v2 missing link table":  linkRegistry + "DROP TABLE client_links",
		"v2 wrong marker":        linkRegistry,
		"v3 missing membership":  "DROP TABLE terminal_projects",
		"v1 partial":             readRegistry + "DROP TABLE owner_reads",
		"v1 wrong marker":        readRegistry,
		"v1 invalid read":        readRegistry + "INSERT INTO client_acks VALUES ('missing','missing')",
		"legacy with new tables": "PRAGMA user_version = 0",
		"missing read state":     legacyRegistry + "PRAGMA user_version = 1",
		"partial migration":      "DROP TABLE client_acks; PRAGMA user_version = 0",
		"altered read table":     "ALTER TABLE owner_reads ADD COLUMN extra TEXT",
		"incomplete legacy":      legacyRegistry + "DROP TABLE direct_messages",
		"altered legacy":         legacyRegistry + "ALTER TABLE agents ADD COLUMN extra TEXT",
		"trigger":                legacyRegistry + "CREATE TRIGGER unexpected BEFORE UPDATE ON owners BEGIN SELECT 1; END",
		"wrong marker":           legacyRegistry,
		"extra owner":            legacyRegistry + "INSERT INTO owners VALUES ('extra','extra',randomblob(32))",
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "profile")
			s, _ := openPersistent(t, dir)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			editRegistry(t, dir, statements)
			if strings.HasSuffix(name, "wrong marker") {
				marker := profileVersion + strings.Repeat("x", sha256.Size)
				if err := os.WriteFile(filepath.Join(dir, "profile"), []byte(marker), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "registry.db")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			rejectPersistent(t, dir, 0)
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
				t.Fatal("failed upgrade changed registry")
			}
		})
	}
}
