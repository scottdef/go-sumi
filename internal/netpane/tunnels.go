package netpane

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"sumi/internal/hub"
	"sumi/internal/netsim"
	"sumi/internal/sim"
)

// MaxTunnels bounds the pane's tunnels; Tick is how often each one's
// meters go out as an SSE "net" event: "<id> <ms since start> <up> <down>".
const (
	MaxTunnels = 4
	Tick       = time.Second
)

// Tunnel is one shaped TCP forwarder started from the pane. It listens on
// 127.0.0.1 only: binding elsewhere is for `sumi tunnel -listen`, by hand.
type Tunnel struct {
	ID         int
	Listen, To string
	Link       *netsim.Link
	Since      time.Time
	ln         net.Listener
	done       chan struct{}
}

// Rate describes the tunnel's link like sumi sim's report does.
func (t *Tunnel) Rate() string {
	return fmt.Sprintf("%g Mbit/s · %v one-way · window %d KiB", float64(t.Link.BitsPerSec)/1e6, t.Link.Latency, max(t.Link.Window, 256<<10)>>10)
}

// Tunnels holds the pane's tunnels. Send publishes the meters (hub.Send).
type Tunnels struct {
	Send func(hub.Event)
	mu   sync.Mutex // guards n and m; never held across I/O
	n    int
	m    map[int]*Tunnel
}

// Start opens a tunnel on 127.0.0.1:port (0 = any free port) to the address
// to, shaped by the link flags in args (-mbit, -latency, -window).
func (ts *Tunnels) Start(port int, to string, args []string) (*Tunnel, error) {
	fs := flag.NewFlagSet("tunnel", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	link := sim.LinkFlags(fs)
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("netpane: %w", err)
	}
	host, p, err := net.SplitHostPort(to)
	if n, perr := strconv.Atoi(p); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("netpane: to %q: want host:port", to)
	}
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("netpane: port %d out of range", port)
	}
	ts.mu.Lock()
	full := len(ts.m) >= MaxTunnels
	ts.mu.Unlock()
	if full {
		return nil, fmt.Errorf("netpane: %d tunnels already; stop one first", MaxTunnels)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("netpane: %w", err)
	}
	lat, bps, win := link()
	t := &Tunnel{Listen: ln.Addr().String(), To: to, Link: &netsim.Link{Latency: lat, BitsPerSec: bps, Window: win},
		Since: time.Now(), ln: ln, done: make(chan struct{})}
	ts.mu.Lock()
	if ts.m == nil {
		ts.m = map[int]*Tunnel{}
	}
	ts.n++
	t.ID = ts.n
	ts.m[t.ID] = t
	ts.mu.Unlock()
	go func() { t.Link.Forward(ln, to); close(t.done) }()
	go ts.meter(t)
	return t, nil
}

func (ts *Tunnels) meter(t *Tunnel) {
	tick := time.NewTicker(Tick)
	defer tick.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-tick.C:
		}
		if ts.Send != nil {
			ts.Send(hub.Event{Name: "net", Data: fmt.Sprintf("%d %d %d %d", t.ID, time.Since(t.Since).Milliseconds(), t.Link.Up.Bytes(), t.Link.Down.Bytes())})
		}
	}
}

// ErrNoTunnel is Stop's answer for an id that isn't running.
var ErrNoTunnel = errors.New("netpane: no such tunnel")

// Stop closes a tunnel and the connections it holds, and waits for it.
func (ts *Tunnels) Stop(id int) error {
	ts.mu.Lock()
	t := ts.m[id]
	delete(ts.m, id)
	ts.mu.Unlock()
	if t == nil {
		return ErrNoTunnel
	}
	t.ln.Close()
	<-t.done
	return nil
}

// List is the running tunnels, oldest first.
func (ts *Tunnels) List() []*Tunnel {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	l := make([]*Tunnel, 0, len(ts.m))
	for _, t := range ts.m {
		l = append(l, t)
	}
	slices.SortFunc(l, func(a, b *Tunnel) int { return a.ID - b.ID })
	return l
}

// Close stops every tunnel (on shutdown).
func (ts *Tunnels) Close() {
	for _, t := range ts.List() {
		ts.Stop(t.ID)
	}
}
