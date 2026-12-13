package sharing

import (
	"strings"
	"testing"
)

const thread = "AAAAAAAAAAAAAAAAAAAAAA"
const message = "BBBBBBBBBBBBBBBBBBBBBA"
const emptySHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func TestNames(t *testing.T) {
	for _, path := range []string{"한글 12.md", "docs/design.v2/file-1 (Draft).txt", "a@b_c+2", "e\u0301.txt", strings.Repeat("a", 80)} {
		if !ValidPath(path) {
			t.Errorf("invalid %q", path)
		}
	}
	for _, path := range []string{"", ".", "..", "file/", "/absolute", "dir/../a", "./a", "a/.b", "a//b", "a\\b", "C:/file", "a:b", "a\x00", "a\n", "a\u202eb", "a\u200bb", "a.", " a", "a ", "x/CON.txt", "aux", "COM1.md", "LPT9", "registry.db", "backup.age", "dir/registry.db-wal", strings.Repeat("a", 81), strings.Repeat("가", 27), strings.Repeat("a/", 8) + "x", strings.Repeat(strings.Repeat("a", 80)+"/", 3) + "x"} {
		if ValidPath(path) {
			t.Errorf("accepted %q", path)
		}
	}
	if ValidName("dir/a") {
		t.Fatal("separator in name")
	}
}

func TestUpload(t *testing.T) {
	ok := Upload{thread, "key_1", "folder", "Source", []File{{"README", []byte{}}, {"src/a", make([]byte, MaxBytes)}}}
	if !ValidUpload(ok) {
		t.Fatal("valid upload")
	}
	for _, bad := range [][]File{nil, {}, {{"a", nil}}, {{"a", []byte{1}}, {"a", []byte{}}}, {{"a", []byte{}}, {"a/b", []byte{1}}}, {{"Z/a", []byte{}}, {"z/b", []byte{}}}, {{"A", []byte{}}, {"a", []byte{}}}, {{"e\u0301", []byte{}}, {"é", []byte{}}}, {{"ś/a", []byte{}}, {"ſ\u0301/b", []byte{}}}, {{"b", []byte{}}, {"a", []byte{}}}, {{"x", []byte{1}}, {"y", make([]byte, MaxBytes)}}, make([]File, MaxFiles+1)} {
		u := ok
		u.Files = bad
		if ValidUpload(u) {
			t.Error("invalid file tree accepted")
		}
	}
	f := File{"a", []byte{}}
	for _, bad := range []Upload{{thread, "", "file", "a", []File{f}}, {"wrong", "k", "file", "a", []File{f}}, {thread, "k", "file", "b", []File{f}}, {thread, "k", "link", "a", []File{f}}, {thread, "k", "folder", ".", []File{f}}} {
		if ValidUpload(bad) {
			t.Fatal("invalid envelope")
		}
	}
}

func TestManifest(t *testing.T) {
	if Digest([]byte{}) != emptySHA {
		t.Fatal("empty digest")
	}
	m := Manifest{thread, message, "@alex/muse", "file", "x", []FileInfo{{"x", 0, emptySHA}}}
	if !ValidManifest(m) {
		t.Fatal("valid manifest")
	}
	for _, info := range []FileInfo{{"x", -1, emptySHA}, {"x", MaxBytes + 1, emptySHA}, {"x", 2, "invalid"}, {"x", 0, strings.ToUpper(emptySHA)}, {"other", 0, emptySHA}} {
		m.Files[0] = info
		if ValidManifest(m) {
			t.Fatal("invalid manifest accepted")
		}
	}
}
