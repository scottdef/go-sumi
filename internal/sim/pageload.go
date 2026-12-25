package sim

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
	"sumi/internal/netsim"
)

// Conns is the HTTP/1.1 browser's connections per host.
const Conns = 6

// MaxAssets bounds one page's replay.
const MaxAssets = 1000

// Page is a page load to estimate: Doc, then Assets, requested from
// Handler as Host over one link. Paths are URL paths with any query, as a
// browser would ask for them.
type Page struct {
	Latency    time.Duration // one-way
	BitsPerSec int64         // shared bottleneck, each direction
	Window     int           // per connection; 0 = 256 KiB
	Handler    http.Handler  // the real server: the preview handler
	Host       string        // the Host header it expects
	Doc        string
	Assets     []string
	Conns      int // per host; 0 = Conns
}

// PageResult is a page load's network time on the fake clock, and its cost.
type PageResult struct {
	Virtual time.Duration   // until the last byte of the last asset
	Doc     time.Duration   // until the document's last byte
	Assets  []time.Duration // when each asset's last byte arrived, in Page.Assets order
	Status  []int           // the document's status, then each asset's
	Bytes   int64           // bytes delivered server→browser, headers included
	Real    time.Duration
	CPU     time.Duration
	Alloc   uint64
}

// PageLoad replays a page as an HTTP/1.1 browser fetches it, for transfer
// time only: each new connection costs one round trip of handshake, the
// document comes first on one connection, then the assets go out over up to
// Conns keep-alive connections (the document's among them). The first round
// is handed out in order; after that each connection takes the next asset as
// it frees up. No DNS, TLS, parsing, layout or script time: assets a script
// would request late are requested as soon as the document is in.
func PageLoad(p Page) (PageResult, error) {
	var res PageResult
	if err := p.check(); err != nil {
		return res, err
	}
	turn <- struct{}{}
	defer func() { <-turn }()
	var errs []error
	err := cost(&res, func() {
		errs = append(errs, bubble.Run(func() {
			link := &netsim.Link{Latency: p.Latency, BitsPerSec: p.BitsPerSec, Window: p.Window}
			ln := link.Listen()
			srv := &http.Server{Handler: p.Handler}
			go srv.Serve(ln)
			errs = append(errs, fetch(p, &res, ln.Dial, time.Sleep))
			srv.Close()
			// The last frame's delivery and its count happen at the same
			// virtual instant as the client's last read; let the link's
			// goroutines finish that instant before reading the meter.
			bubble.Wait()
			res.Bytes = link.Down.Bytes()
		}))
	})
	return res, errors.Join(append(errs, err)...)
}

// MeasurePage loads the same page on the wall clock from a real server
// through addr, a tunnel shaped by p's link (netsim.Forward), and reports
// the time it took. A loopback handshake with the tunnel costs nothing, so
// each new connection waits one round trip first, as PageLoad assumes;
// everything after that is real TCP, real net/http and the real link model.
// p.Handler is not used: the server is whatever addr leads to.
func MeasurePage(p Page, addr string) (PageResult, error) {
	var res PageResult
	if err := p.check(); err != nil {
		return res, err
	}
	var d net.Dialer
	var errs []error
	err := cost(&res, func() {
		errs = append(errs, fetch(p, &res, func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "tcp", addr)
		}, netsim.Wait))
	})
	return res, errors.Join(append(errs, err)...)
}

func (p *Page) check() error {
	if p.Conns <= 0 {
		p.Conns = Conns
	}
	if len(p.Assets) > MaxAssets {
		return fmt.Errorf("sim: %d assets; at most %d", len(p.Assets), MaxAssets)
	}
	if w := max(p.Window, 256<<10); int64(p.Conns)*int64(w) > MaxInFlight {
		return fmt.Errorf("sim: %d connections × %d KiB window could hold more than %d MiB in flight", p.Conns, w>>10, MaxInFlight>>20)
	}
	return nil
}

// cost runs f and adds what it cost the host to res. (Cost is the same
// for any func, run in a bubble of its own.)
func cost(res *PageResult, f func()) error {
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	cpu0, real0 := budget.CPU(), time.Now()
	f()
	res.Real, res.CPU = time.Since(real0), budget.CPU()-cpu0
	runtime.ReadMemStats(&m1)
	res.Alloc = m1.TotalAlloc - m0.TotalAlloc
	return nil
}

// fetch is the browser: on whichever clock its caller runs, through dial.
// wait is how it waits: time.Sleep in a bubble, netsim.Wait on the wall clock.
func fetch(p Page, res *PageResult, dialer func(ctx context.Context, n, a string) (net.Conn, error), wait func(time.Duration)) error {
	start := time.Now()
	dial := func(ctx context.Context, n, a string) (net.Conn, error) {
		wait(2 * p.Latency) // SYN, SYN-ACK; the request rides with the ACK
		return dialer(ctx, n, a)
	}
	get := func(c *http.Client, path string) (int, error) {
		req, err := http.NewRequest("GET", "http://"+p.Host+path, nil)
		if err != nil {
			return 0, err
		}
		resp, err := c.Do(req)
		if err != nil {
			return 0, err
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode, err
	}
	clients := make([]*http.Client, min(p.Conns, max(1, len(p.Assets))))
	for i := range clients {
		clients[i] = &http.Client{Transport: &http.Transport{DialContext: dial, MaxConnsPerHost: 1, DisableCompression: true}}
	}
	defer func() {
		for _, c := range clients {
			c.Transport.(*http.Transport).CloseIdleConnections()
		}
	}()
	res.Status = make([]int, 1+len(p.Assets))
	code, err := get(clients[0], p.Doc)
	res.Status[0], res.Doc = code, time.Since(start)
	if err != nil {
		return fmt.Errorf("sim: %s: %w", p.Doc, err)
	}
	res.Assets = make([]time.Duration, len(p.Assets))
	next := make(chan int, len(p.Assets))
	for i := len(clients); i < len(p.Assets); i++ {
		next <- i
	}
	close(next)
	type done struct {
		i, code int
		err     error
	}
	finished := make(chan done)
	for w, c := range clients {
		if w >= len(p.Assets) {
			break
		}
		go func() {
			for i := w; ; {
				code, err := get(c, p.Assets[i])
				res.Assets[i] = time.Since(start) // before the send, which publishes it
				finished <- done{i, code, err}
				var ok bool
				if i, ok = <-next; !ok {
					return
				}
			}
		}()
	}
	var errs []error
	for range p.Assets {
		d := <-finished
		res.Status[1+d.i] = d.code
		if d.err != nil {
			errs = append(errs, fmt.Errorf("sim: %s: %w", p.Assets[d.i], d.err))
		}
	}
	res.Virtual = res.Doc
	for _, t := range res.Assets {
		res.Virtual = max(res.Virtual, t)
	}
	return errors.Join(errs...)
}
