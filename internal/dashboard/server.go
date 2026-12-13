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
	"strings"
	"sync"
	"time"

	"agent-messenger/internal/identity"
)

// Server owns its loopback listeners and either disposable or persistent storage.
type Server struct {
	url         string
	dir         string // only disposable directories may be removed
	profile     io.Closer
	registry    *identity.Registry
	http, guest *http.Server
	cancel      context.CancelFunc
	maintenance sync.WaitGroup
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
	if err := validateAssets(assets); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "owner-dashboard-")
	if err != nil {
		return nil, errors.New("dashboard directory creation failed")
	}
	s := &Server{dir: dir, done: make(chan struct{})}
	s.registry, err = identity.Open(filepath.Join(dir, "registry.db"))
	if err != nil {
		return nil, errors.Join(errors.New("dashboard storage unavailable"), s.Close())
	}
	service, err := newDemoService(context.Background(), s.registry)
	if err != nil {
		return nil, errors.Join(errors.New("dashboard setup failed"), s.Close())
	}
	listener, err := listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.Join(errors.New("dashboard listen failed"), s.Close())
	}
	s.serve(listener, nil, handler{host: listener.Addr().String(), assets: assets, service: service})
	return s, nil
}

func validateAssets(assets fs.FS) error {
	if assets == nil {
		return errors.New("missing dashboard assets")
	}
	if entry, err := fs.Stat(assets, "index.html"); err != nil || !entry.Mode().IsRegular() {
		return errors.New("missing dashboard entry point")
	}
	return nil
}

func (s *Server) serve(listener, upstream net.Listener, h handler) {
	s.url = "http://" + h.host
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	if h.service.persistent {
		s.maintenance.Go(func() { h.service.maintainRetention(ctx) })
	}
	// Finish setup before either Serve loop can trigger Close.
	s.served = make(chan error, 2)
	s.http = s.httpServer(ctx, h)
	if upstream != nil {
		h.service.publishGuestWake(ctx, time.Now())
		s.maintenance.Go(func() { h.service.maintainGuestWake(ctx) })
		host := strings.TrimPrefix(h.service.guestOrigin, "https://")
		s.guest = s.httpServer(ctx, newGuestIngress(host, h.service))
		go s.runHTTP(s.guest, upstream)
	}
	go s.runHTTP(s.http, listener)
}

func (s *Server) httpServer(ctx context.Context, h http.Handler) *http.Server {
	return &http.Server{
		Handler:                      h,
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
}

func (s *Server) runHTTP(server *http.Server, listener net.Listener) {
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		s.served <- errors.New("dashboard service failed")
		s.Close()
		return
	}
	s.served <- nil
}

// Requests enforce their own deadlines. The timer also expires content
// while no owner or agent is using a persistent profile.
func (s *Service) maintainRetention(ctx context.Context) {
	ticks := time.NewTicker(time.Minute)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			s.mu.Lock()
			err := s.registry.Expire(ctx)
			s.mu.Unlock()
			if err != nil && ctx.Err() == nil {
				log.Print("dashboard retention check failed, retrying in one minute")
			}
		}
	}
}

func (s *Server) URL() string { return s.url }

// Done closes after cleanup, including on unexpected listener failure.
func (s *Server) Done() <-chan struct{} { return s.done }

// Close stops the server and returns the same result on repeated calls.
func (s *Server) Close() error {
	s.once.Do(func() {
		defer close(s.done)
		if s.http != nil {
			s.cancel()
			servers := []*http.Server{s.http}
			if s.guest != nil {
				servers = append(servers, s.guest)
			}
			for _, server := range servers {
				if server.Close() != nil {
					s.err = errors.New("dashboard HTTP close failed")
				}
			}
			// Wait for both Serve loops to stop accepting connections before
			// waiting for handlers that may still be touching SQLite.
			for range servers {
				s.err = errors.Join(s.err, <-s.served)
			}
			s.connections.Wait()
			s.maintenance.Wait()
		}
		if s.registry != nil && s.registry.Close() != nil {
			s.err = errors.Join(s.err, errors.New("dashboard storage close failed"))
		}
		if s.profile != nil && s.profile.Close() != nil {
			s.err = errors.Join(s.err, errors.New("dashboard profile close failed"))
		}
		if s.dir != "" && os.RemoveAll(s.dir) != nil {
			s.err = errors.Join(s.err, errors.New("dashboard directory removal failed"))
		}
	})
	return s.err
}
