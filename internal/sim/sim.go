// Package sim estimates transfers by running the real net/http stack over a
// netsim link inside a bubble: minutes of network time cost milliseconds.
package sim

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
	"sumi/internal/netsim"
)

// MaxInFlight bounds clients × window: every in-flight byte is real memory.
// One Transfer runs at a time (turn), so the bound holds for the process.
const MaxInFlight = 16 << 20

// MaxSamples bounds Result.Samples: past it, the series halves its
// resolution (every other sample, twice the interval).
const MaxSamples = 1024

var turn = make(chan struct{}, 1)

type Spec struct {
	Latency    time.Duration // one-way
	BitsPerSec int64         // shared bottleneck, each direction
	Window     int           // per connection; 0 = 256 KiB
	Jitter     time.Duration // netsim.Link.Jitter
	Loss       float64       // netsim.Link.Loss, in [0, 1)
	Seed       uint64        // seeds jitter and loss on every hop: same seed, same run
	Hops       []Hop         // further links toward the server, in order
	Clients    int           // concurrent downloads sharing the link
	Size       int64         // bytes per download (ignored if Handler is set)
	Handler    http.Handler  // what the server runs; nil = Size zero bytes
	Every      time.Duration // sample delivered bytes this often (virtual time); 0 = no samples
}

// Hop is one more link on the path from the clients to the server.
type Hop struct {
	Latency    time.Duration
	BitsPerSec int64
	Window     int
	Jitter     time.Duration
	Loss       float64
}

// path is the spec's links, the clients' first; each hop draws its noise
// from its own seed.
func (s Spec) path() netsim.Path {
	p := netsim.Path{{Latency: s.Latency, BitsPerSec: s.BitsPerSec, Window: s.Window, Jitter: s.Jitter, Loss: s.Loss, Seed: s.Seed}}
	for i, h := range s.Hops {
		p = append(p, &netsim.Link{Latency: h.Latency, BitsPerSec: h.BitsPerSec, Window: h.Window,
			Jitter: h.Jitter, Loss: h.Loss, Seed: s.Seed + uint64(i) + 1})
	}
	return p
}

// window is what one connection can hold in flight across the path: every
// hop has its own window.
func (s Spec) window() int64 {
	w := int64(max(s.Window, 256<<10))
	for _, h := range s.Hops {
		w += int64(max(h.Window, 256<<10))
	}
	return w
}

type Result struct {
	Virtual time.Duration   // simulated time until the last client finished
	Clients []time.Duration // simulated completion time of each client
	Bytes   int64           // bytes delivered server→clients
	Real    time.Duration   // host wall time the simulation took
	CPU     time.Duration   // host CPU time it took
	Alloc   uint64          // bytes it allocated
	Samples []int64         // bytes delivered server→clients by k·Every, k = 1, 2, …
	Every   time.Duration   // the samples' interval: Spec.Every, doubled each time MaxSamples was reached
}

// Transfer runs Spec.Clients concurrent GETs. Virtual time models only the
// network: CPU work takes zero time on the fake clock, so Result.CPU is
// the other half of the cost.
func Transfer(s Spec) (Result, error) {
	var res Result
	if w := s.window(); s.Clients < 1 || int64(s.Clients)*w > MaxInFlight {
		return res, fmt.Errorf("sim: %d clients × %d KiB of windows could hold more than %d MiB in flight; "+
			"the simulation must fit sumi's 32 MiB budget", s.Clients, w>>10, MaxInFlight>>20)
	}
	if s.Loss < 0 || s.Loss >= 1 {
		return res, fmt.Errorf("sim: loss %g is outside [0, 1)", s.Loss)
	}
	for _, h := range s.Hops {
		if h.Loss < 0 || h.Loss >= 1 {
			return res, fmt.Errorf("sim: hop loss %g is outside [0, 1)", h.Loss)
		}
	}
	turn <- struct{}{}
	defer func() { <-turn }()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	cpu0, real0 := budget.CPU(), time.Now()
	var errs []error
	err := bubble.Run(func() {
		path := s.path()
		link := path[0] // the clients' link: what they receive is what it delivers
		ln := path.Listen()
		h := s.Handler
		if h == nil {
			h = zeros(s.Size)
		}
		srv := &http.Server{Handler: h}
		go srv.Serve(ln)
		type done struct {
			i   int
			d   time.Duration
			err error
		}
		ch := make(chan done)
		stop, sampled := make(chan struct{}), make(chan struct{})
		start := time.Now()
		go func() { // the sampler: a timer per tick keeps it on the fake clock
			defer close(sampled)
			if res.Every = s.Every; s.Every <= 0 {
				return
			}
			for {
				select {
				case <-stop:
					return
				case <-time.After(res.Every - time.Since(start)%res.Every):
				}
				if res.Samples = append(res.Samples, link.Down.Bytes()); len(res.Samples) == MaxSamples {
					for i := range MaxSamples / 2 { // keep 2e, 4e, …: the grid of the doubled interval
						res.Samples[i] = res.Samples[2*i+1]
					}
					res.Samples, res.Every = res.Samples[:MaxSamples/2], 2*res.Every
				}
			}
		}()
		for i := range s.Clients {
			go func() {
				// Tag each client's connections, so its noise and its rank
				// on a shared wire are its own whatever the schedule.
				dial := func(ctx context.Context, _, _ string) (net.Conn, error) { return ln.DialTag(ctx, uint64(i)+1) }
				tr := &http.Transport{DialContext: dial}
				defer tr.CloseIdleConnections()
				resp, err := (&http.Client{Transport: tr}).Get("http://netsim/")
				if err == nil {
					_, err = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
				ch <- done{i, time.Since(start), err}
			}()
		}
		res.Clients = make([]time.Duration, s.Clients)
		for range s.Clients {
			d := <-ch
			res.Clients[d.i], res.Virtual = d.d, max(res.Virtual, d.d)
			errs = append(errs, d.err)
		}
		close(stop)
		<-sampled
		srv.Close()
		bubble.Wait() // let the last delivery be counted: see PageLoad
		res.Bytes = link.Down.Bytes()
	})
	res.Real, res.CPU = time.Since(real0), budget.CPU()-cpu0
	runtime.ReadMemStats(&m1)
	res.Alloc = m1.TotalAlloc - m0.TotalAlloc
	return res, errors.Join(append(errs, err)...)
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func zeros(n int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
		io.CopyN(w, zeroReader{}, n)
	})
}
