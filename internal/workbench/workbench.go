// Package workbench wires root, session, guard, api and ui into the server
// that `sumi [dir]` runs.
package workbench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"sumi/internal/api"
	"sumi/internal/guard"
	"sumi/internal/launch"
	"sumi/internal/root"
	"sumi/internal/server"
	"sumi/internal/session"
	"sumi/internal/ui"
)

// ShutdownWait bounds how long open requests may keep sumi from exiting.
const ShutdownWait = 2 * time.Second

type Config struct {
	Dir     string
	RO      bool // refuse every write
	Exec    bool // reserved for ctl (P3)
	NoOpen  bool // print the URL, don't launch a browser
	Version string
	Out     io.Writer // the URL and status lines
}

// Handler is the UI origin: the handshake first, then everything behind guard.
func Handler(r *root.Root, s *session.Session, ro bool) http.Handler {
	files := (&api.API{Root: r, RO: ro}).Handler()
	m := http.NewServeMux()
	m.Handle("/api/", files)
	m.Handle("/f/", files)
	m.Handle("/", ui.Handler())
	return s.Handshake(guard.Wrap(m, s.Addr, s.Cookie, s.Token))
}

// Run serves the workbench on loopback until ctx ends, then shuts down.
func Run(ctx context.Context, c Config) error {
	r, err := root.Open(c.Dir)
	if err != nil {
		return fmt.Errorf("workbench: %w", err)
	}
	defer r.Close()
	ln, addr, err := server.Listen()
	if err != nil {
		return err
	}
	s := session.New(ln.Addr().(*net.TCPAddr).Port)
	if s.Addr != addr {
		ln.Close()
		return fmt.Errorf("workbench: listener at %s, session for %s", addr, s.Addr)
	}
	srv := server.New(Handler(r, s, c.RO))
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	mode := ""
	if c.RO {
		mode = " (read-only)"
	}
	fmt.Fprintf(c.Out, "sumi %s: %s%s\n", c.Version, c.Dir, mode)
	launch.Announce(c.Out, s.URL(), c.NoOpen)

	select {
	case err := <-errc:
		return fmt.Errorf("workbench: %w", err)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), ShutdownWait)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("workbench: shutdown: %w", err)
	}
	srv.Close() // whatever outlived the wait
	return nil
}
