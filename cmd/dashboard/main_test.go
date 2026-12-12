//go:build dashboard

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"testing"
)

func TestCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	for _, args := range [][]string{{"-data", ""}, {"-port", "0"}, {"-other"}, {"extra"}} {
		if run(ctx, args, &out) == nil || out.Len() != 0 {
			t.Fatal("invalid arguments started a dashboard")
		}
	}
	if run(ctx, nil, &out) != nil || !bytes.HasPrefix(out.Bytes(), []byte("http://127.0.0.1:")) || bytes.Contains(out.Bytes(), []byte("Setup")) {
		t.Fatal("wrong demo output")
	}
	out.Reset()
	dir := filepath.Join(t.TempDir(), "profile")
	if err := run(ctx, []string{"-data", dir, "-port", "0"}, &out); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile("^http://localhost:[1-9][0-9]*\nSetup alex [A-Za-z0-9_-]{43}\nSetup sam [A-Za-z0-9_-]{43}\n$").Match(out.Bytes()) {
		t.Fatal("missing or unexpected account output")
	}
}
