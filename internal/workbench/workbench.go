// Package workbench wires root, session, guard, api, ui, the preview origin
// and the file watcher into the servers that `sumi [dir]` runs.
package workbench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"time"

	"sumi/internal/api"
	"sumi/internal/charts"
	"sumi/internal/ctl"
	"sumi/internal/guard"
	"sumi/internal/hub"
	"sumi/internal/launch"
	"sumi/internal/netpane"
	"sumi/internal/preview"
	"sumi/internal/root"
	"sumi/internal/search"
	"sumi/internal/server"
	"sumi/internal/session"
	"sumi/internal/ui"
	"sumi/internal/watch"
)

// ShutdownWait bounds how long open requests may keep sumi from exiting.
const ShutdownWait = 2 * time.Second

// Coalesce is how long a burst of changes may take to settle before the
// preview reloads once for all of it.
const Coalesce = 50 * time.Millisecond

type Config struct {
	Dir     string
	RO      bool // refuse every write
	Exec    bool // reserved for ctl (P3)
	NoOpen  bool // print the URL, don't launch a browser
	Version string
	Out     io.Writer                            // the URL and status lines
	Err     io.Writer                            // warnings; os.Stderr when nil
	Sim     func(args []string, w io.Writer) int // the Sim command: `sumi sim` itself
}

// Options are what the UI origin serves besides files.
type Options struct {
	RO      bool
	Preview string        // the preview origin, http://127.0.0.1:Q
	Events  http.Handler  // GET /events
	Ctl     http.Handler  // POST /ctl
	API     *api.API      // shared with ctl; made from r and RO when nil
	Net     *netpane.Pane // the Network pane; one with no meter feed when nil
}

// Handler is the UI origin: the handshake first, then everything behind guard.
func Handler(r *root.Root, s *session.Session, o Options) http.Handler {
	if o.API == nil {
		o.API = &api.API{Root: r, RO: o.RO}
	}
	files := o.API.Handler()
	m := http.NewServeMux()
	m.Handle("/api/", files)
	m.Handle("/f/", files)
	m.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "preview %s\nro %v\n", o.Preview, o.RO)
	})
	m.Handle("GET /api/search", search.Handler(r))
	m.Handle("GET "+charts.Script, charts.Asset())
	m.Handle("GET /chart/sim", netpane.SimChart())
	if o.Net == nil {
		o.Net = &netpane.Pane{Tunnels: &netpane.Tunnels{}}
	}
	m.Handle("/net", o.Net.Handler())
	m.Handle("/net/", o.Net.Handler())
	if o.Events != nil {
		m.Handle("/events", o.Events)
	}
	if o.Ctl != nil {
		m.Handle("/ctl", o.Ctl)
	}
	m.Handle("/", ui.Handler(o.Preview))
	return s.Handshake(guard.Wrap(m, s.Addr, s.Cookie, s.Token))
}

// Relay turns coalesced batches of changed paths into events: an "fs"
// event per path, then a "reload" for every preview session whose page
// loaded one of them ("." reloads them all). It returns when batches closes.
func Relay(batches <-chan []string, pv *preview.Preview, h *hub.Hub) {
	for b := range batches {
		for _, p := range b {
			h.Publish(p)
		}
		sids := pv.Affected(b)
		if slices.Contains(b, watch.All) {
			sids = pv.Sessions()
		}
		for _, sid := range sids {
			h.Send(hub.Event{Name: "reload", Data: sid})
		}
	}
}

// Run serves the workbench and its preview on loopback until ctx ends,
// then shuts both down.
func Run(ctx context.Context, c Config) error {
	if c.Err == nil {
		c.Err = os.Stderr
	}
	ctx, exit := context.WithCancel(ctx) // the Exit command
	defer exit()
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
	pln, paddr, err := server.Listen()
	if err != nil {
		ln.Close()
		return err
	}
	pv := preview.New(r, paddr, "http://"+s.Addr)
	events := hub.New()
	w := watch.New(r, c.Err)
	relayed := make(chan struct{})
	go func() { Relay(hub.Coalesce(w.Events(), Coalesce), pv, events); close(relayed) }()

	files := &api.API{Root: r, RO: c.RO}
	commands := ctl.New(ctl.Env{API: files, Exec: c.Exec, UI: events.Send, Exit: exit, Sim: c.Sim, Preview: "http://" + paddr})
	tunnels := &netpane.Tunnels{Send: events.Send}
	net := &netpane.Pane{Tunnels: tunnels, Upstream: paddr, Preview: pv}
	srv := server.New(Handler(r, s, Options{RO: c.RO, Preview: "http://" + paddr, Events: events, Ctl: commands, API: files, Net: net}))
	srv.RegisterOnShutdown(events.Close) // open event streams would hold Shutdown for its whole wait
	srv.RegisterOnShutdown(tunnels.Close)
	psrv := server.New(pv)
	errc := make(chan error, 2)
	go func() { errc <- srv.Serve(ln) }()
	go func() { errc <- psrv.Serve(pln) }()

	if remove, err := ctl.Publish(ctl.Info{Addr: s.Addr, Cookie: s.Cookie, Token: s.Token, Dir: r.Dir(), PID: os.Getpid()}); err != nil {
		fmt.Fprintf(c.Err, "sumi: %v; sumi ctl won't find this instance\n", err)
	} else {
		defer remove()
	}

	mode := ""
	if c.RO {
		mode = " (read-only)"
	}
	if c.Exec {
		mode += " (-exec: tag lines run shell commands)"
	}
	fmt.Fprintf(c.Out, "sumi %s: %s%s\n", c.Version, c.Dir, mode)
	fmt.Fprintf(c.Out, "preview: http://%s/\n", paddr)
	launch.Announce(c.Out, s.URL(), c.NoOpen)

	var runErr error
	select {
	case err := <-errc:
		runErr = fmt.Errorf("workbench: %w", err)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), ShutdownWait)
	defer cancel()
	for _, x := range []*http.Server{srv, psrv} {
		if err := x.Shutdown(sctx); err != nil && !errors.Is(err, context.DeadlineExceeded) && runErr == nil {
			runErr = fmt.Errorf("workbench: shutdown: %w", err)
		}
		x.Close() // whatever outlived the wait
	}
	w.Close()
	<-relayed
	return runErr
}
