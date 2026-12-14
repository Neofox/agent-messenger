package dashboard

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func demoAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":         {Data: []byte("demo")},
		"assets/app.js":      {Data: []byte("app")},
		"assets/theme.css":   {Data: []byte("style")},
		"assets/mark.png":    {Data: []byte("mark")},
		"assets/font.woff2":  {Data: []byte("font")},
		"assets/.private.js": {Data: []byte("private")},
		"api/test.js":        {Data: []byte("private")},
		".env":               {Data: []byte("private")},
		"registry.db":        {Data: []byte("private")},
	}
}

func startDemo(t *testing.T) *Server {
	t.Helper()
	s, err := Start(demoAssets())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestServerLifecycle(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	s := startDemo(t)
	host := strings.TrimPrefix(s.URL(), "http://")
	ip, port, err := net.SplitHostPort(host)
	if err != nil || ip != "127.0.0.1" || port == "" || port == "0" {
		t.Fatal("expected ephemeral IPv4 loopback URL")
	}
	info, err := os.Stat(s.dir)
	if err != nil || filepath.Dir(s.dir) != root || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		t.Fatal("expected private directory")
	}
	other := startDemo(t)
	if other.dir == s.dir || other.URL() == s.URL() {
		t.Fatal("shared demo resources")
	}
	exchange(t, request(t, s, "GET", "/", ""), 200)
	conn, err := net.DialTimeout("tcp4", host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("GET / HTTP/1.1\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("open connection after Close")
	}
	if _, err := os.Stat(s.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("registry directory retained")
	}
	if c, err := net.DialTimeout("tcp4", host, time.Second); err == nil {
		c.Close()
		t.Fatal("listener still open")
	}
	exchange(t, request(t, other, "GET", seanPath, ""), 200)
}

func TestServerStartupFailure(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	if s, err := Start(fstest.MapFS{}); err == nil || s != nil {
		t.Fatal("started without entry point")
	}
	s, err := start(demoAssets(), func(network, address string) (net.Listener, error) {
		if network != "tcp4" || address != "127.0.0.1:0" {
			t.Fatal("unsafe listener")
		}
		return nil, errors.New("private failure")
	})
	if err == nil || s != nil || strings.Contains(err.Error(), "private failure") || strings.Contains(err.Error(), root) {
		t.Fatal("startup failure not sanitized")
	}
	files, err := os.ReadDir(root)
	if err != nil || len(files) != 0 {
		t.Fatal("failed startup leaked private state")
	}
}

func TestServerServeFailure(t *testing.T) {
	s, err := start(demoAssets(), func(network, address string) (net.Listener, error) {
		ln, err := net.Listen(network, address)
		if err != nil {
			return nil, err
		}
		return ln, ln.Close()
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("did not shut down on listener failure")
	}
	if err := s.Close(); err == nil || err.Error() != "dashboard service failed" {
		t.Fatal("missing or unsafe listener failure")
	}
	if _, err := os.Stat(s.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed listener leaked state")
	}
}
