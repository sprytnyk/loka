package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/sprytnyk/loka/internal/desktop"
	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
)

type Server struct {
	version, key string
	pick         func(desktop.Kind) ([]string, error)
	drops        repository.Drops
	Session      *service.Session
	OnlyLinks    bool
	Devices      *network.Discovery
}

func New(version string, session *service.Session) *Server {
	return &Server{
		version: version,
		key:     transfer.RandomToken(24),
		pick:    desktop.Pick,
		drops:   repository.NewDrops(),
		Session: session,
	}
}

func (s *Server) Close() {
	s.Session.Stop()
	s.Session.Wait()
	s.drops.Close()
}

// Serve answers on ln until ctx is done, over TLS and plain HTTP on the
// same port.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          log.New(quietHandshakes{os.Stderr}, "", log.LstdFlags),
		ConnState:         network.ConnState,
		ConnContext:       network.ConnContext,
	}
	plain, secure := network.Split(ln, s.Session.Trust.ServerConfig())
	listeners := []net.Listener{plain, secure}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		s.Session.Stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
		srv.Close()
	})
	ended := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() { ended <- srv.Serve(l) }()
	}
	var first error
	for range listeners {
		if err := <-ended; !errors.Is(err, http.ErrServerClosed) && first == nil {
			first = err
			srv.Close() // stop the other listener too
		}
	}
	if !stop() {
		<-stopped
	}
	s.Close()
	return first
}

// quietHandshakes drops log lines about failed TLS handshakes. A browser
// that doesn't trust this device yet makes one on each visit, as the page
// checks whether it can move to HTTPS.
type quietHandshakes struct{ w io.Writer }

func (q quietHandshakes) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("TLS handshake error")) {
		return len(p), nil
	}
	return q.w.Write(p)
}
