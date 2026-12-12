package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func demoTemp(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, root)
	}
	if err := os.WriteFile(filepath.Join(root, "sibling"), []byte("keep"), 0600); err != nil {
		t.Fatal("could not create sibling")
	}
	return root
}

func assertClean(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "sibling" {
		t.Fatal("unexpected files in temporary directory")
	}
	data, err := os.ReadFile(filepath.Join(root, "sibling"))
	if err != nil || string(data) != "keep" {
		t.Fatal("sibling changed")
	}
}

func TestIdentities(t *testing.T) {
	root := demoTemp(t)
	var out bytes.Buffer
	if err := run(&out); err != nil {
		t.Fatal("identity demonstration failed")
	}
	assertClean(t, root)
	const want = `Alex approved @alex/muse.
Sam approved @sam/muse.
The pending third agent could not read, send or listen.
The registry denied invitation replay and cross-owner approval.
Alex rotated the read key. Only the replacement worked for read access.
Alex revoked send access. Listen access still worked.
Alex permanently disabled @alex/muse.
After reopen, @alex/muse stayed disabled and @sam/muse retained all three scopes.
Alex's audit contained nine events, including read rotation, send revocation and disablement.
Sam's audit contained four events for owner creation and Muse enrollment.
Cleanup complete.
`
	if out.String() != want {
		t.Fatal("unexpected or unsafe output")
	}
}

type failingWriter struct {
	t     *testing.T
	root  string
	wrote bool
}

func (w *failingWriter) Write([]byte) (int, error) {
	assertClean(w.t, w.root)
	w.wrote = true
	return 0, errors.New("private writer diagnostic")
}

func TestOutputFailure(t *testing.T) {
	w := &failingWriter{t: t, root: demoTemp(t)}
	if err := run(w); err == nil || err.Error() != "identity demonstration failed" {
		t.Fatal("missing or unsafe error")
	}
	if !w.wrote {
		t.Fatal("failure occurred before output")
	}
	assertClean(t, w.root)
}
