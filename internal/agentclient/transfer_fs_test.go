//go:build (linux && !android) || (darwin && !ios)

package agentclient

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"

	"agent-messenger/internal/sharing"
)

func transferFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureSource(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	dir := filepath.Join(root, "bundle")
	file := filepath.Join(dir, "a", "one")
	transferFixture(t, file, []byte{0, 255})
	transferFixture(t, filepath.Join(dir, "a.txt"), nil)
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	kind, name, files, err := captureSource(dir, profile)
	want := []sharing.File{{Path: "a.txt", Data: []byte{}}, {Path: "a/one", Data: []byte{0, 255}}}
	if err != nil || kind != "folder" || name != "bundle" || !reflect.DeepEqual(files, want) {
		t.Fatalf("folder returned %q %q %#v %v", kind, name, files, err)
	}
	kind, name, files, err = captureSource(file, profile)
	if err != nil || kind != "file" || name != "one" || !reflect.DeepEqual(files, []sharing.File{{Path: "one", Data: []byte{0, 255}}}) {
		t.Fatalf("file returned %q %q %#v %v", kind, name, files, err)
	}
}

func TestSaveDownload(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	files := []sharing.File{{Path: "a.txt", Data: []byte{}}, {Path: "b/one", Data: []byte{0, 255}}, {Path: "b/two", Data: []byte("ok")}}
	if err := saveDownload(filepath.Join(root, "bundle"), profile, "folder", files); err != nil {
		t.Fatal(err)
	}
	if err := saveDownload(filepath.Join(root, "single"), profile, "file", files[1:2]); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"bundle", "bundle/b"} {
		if info, err := os.Lstat(filepath.Join(root, path)); err != nil || info.Mode() != os.ModeDir|0700 {
			t.Errorf("expected private directory %q, got %v %v", path, info, err)
		}
	}
	for path, want := range map[string][]byte{"bundle/a.txt": {}, "bundle/b/one": {0, 255}, "bundle/b/two": []byte("ok"), "single": {0, 255}} {
		file := filepath.Join(root, path)
		if info, err := os.Lstat(file); err != nil || info.Mode() != 0600 {
			t.Errorf("expected private file %q, got %v %v", path, info, err)
		}
		if data, err := os.ReadFile(file); err != nil || !bytes.Equal(data, want) {
			t.Errorf("wrong contents %q %v %v", path, data, err)
		}
	}
}

func rejectSource(t *testing.T, path, profile string) {
	t.Helper()
	kind, name, files, err := captureSource(path, profile)
	if (err != errInput && err != errUnavailable) || kind != "" || name != "" || files != nil {
		t.Errorf("expected complete refusal for %q, got %q %q %d files, error %v", path, kind, name, len(files), err)
	}
}

func TestCaptureOtherProfile(t *testing.T) {
	own, _ := sessionProfile(t, "@alex/nova", 7373)
	other, _ := sessionProfile(t, "@alex/iris", 7373)
	renamed := filepath.Join(t.TempDir(), "backup")
	if err := os.Rename(other, renamed); err != nil {
		t.Fatal("prepare private profile fixture")
	}
	rejectSource(t, renamed, own)
	rejectSource(t, filepath.Dir(renamed), own)
}

func TestHiddenWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	hidden := filepath.Join(root, ".cache")
	transferFixture(t, filepath.Join(hidden, "note"), []byte("private"))
	t.Chdir(hidden)
	rejectSource(t, "note", profile)
	files := []sharing.File{{Path: "note", Data: []byte("private")}}
	if saveDownload("copy", profile, "file", files) == nil {
		t.Fatal("accepted a relative destination inside a hidden directory")
	}
}

func TestCaptureSourceBoundaries(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	dir := filepath.Join(root, "bundle")
	for i := 0; i < 32; i++ {
		transferFixture(t, filepath.Join(dir, strconv.Itoa(i)), make([]byte, 16384))
	}
	if _, _, files, err := captureSource(dir, profile); err != nil || len(files) != 32 {
		t.Fatalf("refused exact limits, got %d files and %v", len(files), err)
	}
	transferFixture(t, filepath.Join(dir, "extra"), nil)
	rejectSource(t, dir, profile)
	if err := os.Remove(filepath.Join(dir, "extra")); err != nil {
		t.Fatal(err)
	}
	transferFixture(t, filepath.Join(dir, "0"), make([]byte, 16385))
	rejectSource(t, dir, profile)
	large := filepath.Join(root, "oversized")
	transferFixture(t, large, make([]byte, 524289))
	rejectSource(t, large, profile)
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0700); err != nil {
		t.Fatal(err)
	}
	rejectSource(t, empty, profile)
}

func TestCaptureSourceRejectsUnsafeEntries(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	rejectSource(t, profile, profile)
	rejectSource(t, root, profile)
	for _, name := range []string{".env", ".hidden/readme", "nested/private.AGE", "registry.db-wal", "a/b/c/d/e/f/g/h/i"} {
		dir := filepath.Join(t.TempDir(), "bundle")
		transferFixture(t, filepath.Join(dir, "safe"), nil)
		transferFixture(t, filepath.Join(dir, name), []byte("private"))
		rejectSource(t, dir, profile)
	}
	for _, link := range []struct {
		name string
		make func(string) error
	}{
		{"symlink", func(path string) error { return os.Symlink("safe", path) }},
		{"hardlink", func(path string) error { return os.Link(filepath.Join(filepath.Dir(path), "safe"), path) }},
		{"fifo", func(path string) error { return syscall.Mkfifo(path, 0600) }},
	} {
		dir := filepath.Join(t.TempDir(), "bundle")
		transferFixture(t, filepath.Join(dir, "safe"), nil)
		path := filepath.Join(dir, link.name)
		if err := link.make(path); err != nil {
			t.Fatal(err)
		}
		rejectSource(t, path, profile)
		rejectSource(t, dir, profile)
	}
}

func TestTransferRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	if err := os.Symlink(root, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	transferFixture(t, filepath.Join(root, "dashboard", "registry.db"), nil)
	files := []sharing.File{{Path: "a", Data: []byte{1}}}
	for _, pair := range [][2]string{
		{"link/file", "file"},
		{"normal/../file", "file"},
		{".hidden/file", ".hidden/file"},
		{"dashboard/sub/file", "dashboard/sub/file"},
		{"name.age", "name.age"},
		{"other/registry.db", "other/registry.db"},
		{".secret", ".secret"},
	} {
		path, actual := root+"/"+pair[0], root+"/"+pair[1]
		transferFixture(t, actual, nil)
		rejectSource(t, path, profile)
		if err := os.Remove(actual); err != nil {
			t.Fatal(err)
		}
		if err := saveDownload(path, profile, "file", files); err != errInput && err != errUnavailable {
			t.Errorf("unexpected save result for %q: %v", path, err)
		}
		if _, err := os.Lstat(actual); !os.IsNotExist(err) {
			t.Errorf("created %q", actual)
		}
	}
}

func TestSaveDownloadRefusesUnsafeManifest(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	dest := filepath.Join(root, "bundle")
	for _, path := range []string{"../escape", "/absolute", "a/../../escape", ".ssh/config", "a", "A", "a/sub", "key.age"} {
		files := []sharing.File{{Path: "a", Data: []byte{}}, {Path: path, Data: []byte{1}}}
		if err := saveDownload(dest, profile, "folder", files); err != errInput {
			t.Errorf("accepted %q: %v", path, err)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != "client" {
		t.Fatal("left partial output")
	}
}

func TestSaveDownloadNeverReplacesExistingEntry(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0700); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(root, "link")
	if err := os.Symlink("client", symlink); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "old")
	transferFixture(t, existing, []byte("old content"))
	files := []sharing.File{{Path: "sub/one", Data: []byte("new content")}}
	for _, dest := range []string{empty, existing, symlink, profile} {
		before, err := os.Lstat(dest)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"file", "folder"} {
			if err := saveDownload(dest, profile, kind, files); err != errUnavailable && err != errInput {
				t.Errorf("unexpected save result %q %q: %v", dest, kind, err)
			}
		}
		if now, err := os.Lstat(dest); err != nil || !os.SameFile(before, now) {
			t.Errorf("replaced %q", dest)
		}
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "old content" {
		t.Error("modified existing file")
	}
	if data, err := os.ReadFile(profile); err != nil || string(data) != "credential" {
		t.Error("modified profile")
	}
	if entries, err := os.ReadDir(empty); err != nil || len(entries) != 0 {
		t.Error("modified directory")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 4 {
		t.Error("left a partial download")
	}
}

func TestSaveDownloadConcurrent(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "client")
	transferFixture(t, profile, []byte("credential"))
	dest := filepath.Join(root, "bundle")
	results := make(chan string, 2)
	for _, version := range []string{"first", "second"} {
		go func() {
			files := []sharing.File{{Path: "one", Data: []byte(version)}, {Path: "two", Data: []byte(version)}}
			if err := saveDownload(dest, profile, "folder", files); err != nil {
				results <- ""
				return
			}
			results <- version
		}()
	}
	a, b := <-results, <-results
	if (a == "") == (b == "") {
		t.Fatal("expected one successful publisher")
	}
	for _, name := range []string{"one", "two"} {
		if data, err := os.ReadFile(filepath.Join(dest, name)); err != nil || string(data) != a+b {
			t.Fatal("partial or mixed contents")
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Error("left staging files")
	}
}
