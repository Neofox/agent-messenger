package pilot

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agent-messenger/internal/api"
	"agent-messenger/internal/mailbox"
)

// Server owns a private mailbox directory for the lifetime of one trial.
type Server struct {
	mu      sync.Mutex
	gate    *Gate
	dir     string
	current *service
	done    chan struct{}
	err     error
}

// A service is replaced in full on each restart.
type service struct {
	http        *http.Server
	client      *http.Client
	base        string
	store       *mailbox.Store
	cancel      context.CancelFunc
	served      chan error
	connections sync.WaitGroup
}

// Start takes ownership of gate, including on startup failure.
func Start(gate *Gate) (*Server, error) {
	if gate == nil {
		return nil, errUnavailable
	}
	dir, err := os.MkdirTemp("", "mailbox-pilot-")
	if err != nil {
		gate.Stop()
		return nil, errors.New("private directory creation failed")
	}
	s := &Server{gate: gate, dir: dir, done: make(chan struct{})}
	if err := s.open(); err != nil {
		return nil, s.finish(err)
	}
	go func() {
		<-gate.Done()
		s.Close()
	}()
	return s, nil
}

func (s *Server) open() error {
	select {
	case <-s.gate.Done():
		return errUnavailable
	default:
	}
	cfg, client, err := localTLS(s.gate.deadline)
	if err != nil {
		return err
	}
	store, err := mailbox.Open(filepath.Join(s.dir, "mailbox.db"))
	if err != nil {
		return errors.New("mailbox open failed")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.Join(errors.New("loopback listen failed"), closeStore(store))
	}
	ctx, cancel := context.WithCancel(context.Background())
	v := &service{
		client: client, base: "https://" + listener.Addr().String(),
		store: store, cancel: cancel, served: make(chan error, 1),
	}
	v.http = &http.Server{
		Handler:                      api.NewAuthorized(store, s.gate.Admit, api.Timing{}),
		DisableGeneralOptionsHandler: true,
		TLSConfig:                    cfg,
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
				v.connections.Add(1)
			case http.StateClosed:
				v.connections.Done()
			}
		},
	}
	s.current = v
	go func() {
		if err := v.http.Serve(tls.NewListener(listener, cfg)); err != http.ErrServerClosed {
			v.served <- errors.New("HTTPS service failed")
			s.gate.Stop()
			return
		}
		v.served <- nil
	}()
	return nil
}

// Client returns the current service's verifying client and URL. Reacquire
// both after Restart. A closed server returns nil and an empty URL.
func (s *Server) Client() (*http.Client, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil, ""
	}
	return s.current.client, s.current.base
}

func closeStore(store *mailbox.Store) error {
	if store.Close() != nil {
		return errors.New("mailbox close failed")
	}
	return nil
}

func (v *service) close() error {
	var err error
	if v.http.Close() != nil {
		err = errors.New("HTTPS close failed")
	}
	v.cancel()
	// Serve has registered every accepted connection by the time it returns.
	// Close interrupts socket I/O but handlers may still be using SQLite.
	serveErr := <-v.served
	v.connections.Wait()
	v.client.CloseIdleConnections()
	return errors.Join(err, serveErr, closeStore(v.store))
}

// Restart reopens the same mailbox under the same gate. Any failure ends the trial.
func (s *Server) Restart() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return errUnavailable
	}
	err := s.current.close()
	s.current = nil
	if err != nil {
		return s.finish(err)
	}
	if err := s.open(); err != nil {
		// A concurrent stop can prevent reopening without failing cleanup.
		return errors.Join(err, s.finish(nil))
	}
	return nil
}

// Done closes after cleanup. Call Close to retrieve any failure.
func (s *Server) Done() <-chan struct{} { return s.done }

func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return s.err
	}
	return s.finish(nil)
}

// finish runs once, during startup or under mu.
func (s *Server) finish(err error) error {
	s.gate.Stop()
	if s.current != nil {
		err = errors.Join(err, s.current.close())
		s.current = nil
	}
	if os.RemoveAll(s.dir) != nil {
		err = errors.Join(err, errors.New("private directory removal failed"))
	}
	s.err = err
	close(s.done)
	return err
}
