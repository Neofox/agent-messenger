//go:build dashboard

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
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
	err := run(ctx, []string{"-data", dir, "-port", "0", "-owners", "sam,alex"}, &out)
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		_, statErr := os.Stat(dir)
		if !errors.Is(err, errors.ErrUnsupported) || out.Len() != 0 || !errors.Is(statErr, os.ErrNotExist) {
			t.Fatal("unsupported persistence must refuse startup before creating a profile")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile("^http://localhost:[1-9][0-9]*\nSetup alex [A-Za-z0-9_-]{43}\nSetup sam [A-Za-z0-9_-]{43}\n$").Match(out.Bytes()) {
		t.Fatal("missing or unexpected account output")
	}
}

func TestPersistentOwnerConfiguration(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no persistent support")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	dir := filepath.Join(t.TempDir(), "new")
	boot := func(flags ...string) error {
		out.Reset()
		return run(ctx, append([]string{"-data", dir, "-port", "0"}, flags...), &out)
	}
	for _, args := range [][]string{nil, {"-owners", ""}, {"-owners", "bad.name"}, {"-owners", "duplicate,duplicate"}, {"-owners", "a,"}, {"-owners", "a", "-owners", "b"}} {
		if boot(args...) == nil || out.Len() != 0 {
			t.Fatal("accepted missing or invalid handles")
		}
		if _, err := os.Stat(filepath.Join(dir, "registry.db")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("failed setup created profile")
		}
	}
	for _, names := range []string{"rhea-2", "zoe,pat_1,bea"} {
		dir = filepath.Join(t.TempDir(), "new")
		if boot("-owners", names) != nil {
			t.Fatal("custom profile creation failed")
		}
		for _, restart := range [][]string{nil, {"-owners", names}} {
			if boot(restart...) != nil {
				t.Fatal("stored configuration lost")
			}
			for _, handle := range strings.Split(names, ",") {
				if !strings.Contains(out.String(), "\nSetup "+handle+" ") {
					t.Fatal("missing setup code")
				}
			}
			if strings.Count(out.String(), "\nSetup ") != strings.Count(names, ",")+1 {
				t.Fatal("unexpected setup codes")
			}
		}
		if boot("-owners", "new") == nil || out.Len() != 0 {
			t.Fatal("accepted changed configuration")
		}
		if boot() != nil {
			t.Fatal("mismatch corrupted profile")
		}
	}
}
