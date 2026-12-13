// Package sharing defines the wire format for immutable snapshots.
// Paths describe files inside a snapshot. They are never local destinations.
package sharing

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	MaxFiles         = 32
	MaxBytes         = 512 << 10
	MaxWire          = 768 << 10
	MaxShares        = 8
	MaxProfileShares = 64
	MaxProfileBytes  = 8 << 20
)

type Upload struct {
	ThreadID string `json:"threadId"`
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Files    []File `json:"files"`
}

type File struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

type Manifest struct {
	ThreadID string     `json:"threadId"`
	ID       string     `json:"id"`
	From     string     `json:"from"`
	Kind     string     `json:"kind"`
	Name     string     `json:"name"`
	Files    []FileInfo `json:"files"`
}

type FileInfo struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

type Content struct {
	ThreadID string `json:"threadId"`
	ID       string `json:"id"`
	Path     string `json:"path"`
	Data     []byte `json:"data"`
	SHA256   string `json:"sha256"`
}

var (
	component = regexp.MustCompile(`^[\pL\pN_+@()\-][\pL\pM\pN_+@(). \-]*$`)
	device    = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
	recordID  = regexp.MustCompile(`^[A-Za-z0-9_-]{21}[AQgw]$`)
	retryKey  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	address   = regexp.MustCompile(`^@[a-z][a-z0-9_-]{0,31}/[a-z][a-z0-9_-]{0,31}$`)
	digest    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Preserve the names for display and retrieval, but detect aliases on
// case-insensitive and normalization-insensitive recipient filesystems.
func folded(name string) string { return norm.NFC.String(cases.Fold().String(norm.NFD.String(name))) }

func ValidName(name string) bool {
	if len(name) > 80 || !component.MatchString(name) || strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return false
	}
	lower := folded(name)
	stem, _, _ := strings.Cut(lower, ".")
	return !device.MatchString(strings.TrimSpace(stem)) && !strings.HasSuffix(lower, ".age") && !strings.HasPrefix(lower, "registry.db")
}

func ValidPath(path string) bool {
	if len(path) > 240 || strings.Count(path, "/") >= 8 {
		return false
	}
	for _, name := range strings.Split(path, "/") {
		if !ValidName(name) {
			return false
		}
	}
	return true
}

// A directory may recur with the same spelling. Files may never recur or
// serve as a parent directory, including through a different spelling.
func validTree(n int, entry func(int) (string, int)) bool {
	if n < 1 || n > MaxFiles {
		return false
	}
	seen := make(map[string]string)
	remaining := MaxBytes
	previous := ""
	for i := 0; i < n; i++ {
		path, size := entry(i)
		if size < 0 || size > remaining || path <= previous || !ValidPath(path) {
			return false
		}
		remaining -= size
		previous = path
		prefix := ""
		parts := strings.Split(path, "/")
		for j, part := range parts {
			prefix += "/" + part
			key := folded(prefix)
			last := j == len(parts)-1
			if prior, ok := seen[key]; ok && (last || prior != prefix) {
				return false
			}
			if last {
				seen[key] = ""
			} else {
				seen[key] = prefix
			}
		}
	}
	return true
}

func ValidFiles(files []File) bool {
	return validTree(len(files), func(i int) (string, int) {
		if files[i].Data == nil {
			return "", -1
		}
		return files[i].Path, len(files[i].Data)
	})
}

func validRoot(kind, name, path string, n int) bool {
	return ValidName(name) && (kind == "folder" || kind == "file" && n == 1 && path == name)
}

func ValidUpload(u Upload) bool {
	return validUpload(u.ThreadID, u.Key, u.Kind, u.Name, u.Files)
}

func validUpload(conversation, key, kind, name string, files []File) bool {
	return recordID.MatchString(conversation) && retryKey.MatchString(key) &&
		ValidFiles(files) && validRoot(kind, name, files[0].Path, len(files))
}

func ValidManifest(m Manifest) bool {
	return validManifest(m.ThreadID, m.ID, m.From, m.Kind, m.Name, m.Files)
}

func validManifest(conversation, id, from, kind, name string, files []FileInfo) bool {
	return recordID.MatchString(id) && recordID.MatchString(conversation) && address.MatchString(from) &&
		validTree(len(files), func(i int) (string, int) {
			f := files[i]
			if !digest.MatchString(f.SHA256) {
				return "", -1
			}
			return f.Path, f.Size
		}) && validRoot(kind, name, files[0].Path, len(files))
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
