package dashboard

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agent-messenger/internal/identity"
)

// Server owns a fresh registry and loopback listener for one simulation.
type Server struct {
	url         string
	dir         string
	registry    *identity.Registry
	http        *http.Server
	cancel      context.CancelFunc
	connections sync.WaitGroup
	served      chan error
	done        chan struct{}
	once        sync.Once
	err         error
}

func Start(assets fs.FS) (*Server, error) {
	return start(assets, net.Listen)
}

func start(assets fs.FS, listen func(string, string) (net.Listener, error)) (*Server, error) {
	if assets == nil {
		return nil, errors.New("missing dashboard assets")
	}
	if entry, err := fs.Stat(assets, "index.html"); err != nil || !entry.Mode().IsRegular() {
		return nil, errors.New("missing dashboard entry point")
	}
	dir, err := os.MkdirTemp("", "owner-dashboard-")
	if err != nil {
		return nil, errors.New("dashboard directory creation failed")
	}
	s := &Server{dir: dir, served: make(chan error, 1), done: make(chan struct{})}
	s.registry, err = identity.Open(filepath.Join(dir, "registry.db"))
	if err != nil {
		return nil, errors.Join(errors.New("dashboard storage unavailable"), s.Close())
	}
	service, err := NewService(context.Background(), s.registry)
	if err != nil {
		return nil, errors.Join(errors.New("dashboard setup failed"), s.Close())
	}
	listener, err := listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.Join(errors.New("dashboard listen failed"), s.Close())
	}
	host := listener.Addr().String()
	s.url = "http://" + host
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.http = &http.Server{
		Handler:                      handler{host: host, assets: assets, service: service},
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     log.New(io.Discard, "", 0),
		ReadHeaderTimeout:            3 * time.Second,
		ReadTimeout:                  5 * time.Second,
		WriteTimeout:                 10 * time.Second,
		IdleTimeout:                  15 * time.Second,
		MaxHeaderBytes:               16 << 10,
		BaseContext:                  func(net.Listener) context.Context { return ctx },
		ConnState: func(_ net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				s.connections.Add(1)
			case http.StateClosed:
				s.connections.Done()
			}
		},
	}
	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.served <- errors.New("dashboard service failed")
			s.Close()
			return
		}
		s.served <- nil
	}()
	return s, nil
}

func (s *Server) URL() string { return s.url }

// Done closes after cleanup, including on unexpected listener failure.
func (s *Server) Done() <-chan struct{} { return s.done }

// Close stops the demo and returns the same result on repeated calls.
func (s *Server) Close() error {
	s.once.Do(func() {
		defer close(s.done)
		if s.http != nil {
			s.cancel()
			if s.http.Close() != nil {
				s.err = errors.New("dashboard HTTP close failed")
			}
			// Wait until Serve can no longer accept connections, then wait
			// for handlers that may still be touching SQLite after Close.
			s.err = errors.Join(s.err, <-s.served)
			s.connections.Wait()
		}
		if s.registry != nil && s.registry.Close() != nil {
			s.err = errors.Join(s.err, errors.New("dashboard storage close failed"))
		}
		if os.RemoveAll(s.dir) != nil {
			s.err = errors.Join(s.err, errors.New("dashboard directory removal failed"))
		}
	})
	return s.err
}
