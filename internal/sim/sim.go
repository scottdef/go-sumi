// Package sim estimates transfers by running the real net/http stack over a
// netsim link inside a bubble: minutes of network time cost milliseconds.
package sim

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
	"sumi/internal/netsim"
)

// MaxInFlight bounds clients × window: every in-flight byte is real memory.
const MaxInFlight = 16 << 20

type Spec struct {
	Latency    time.Duration // one-way
	BitsPerSec int64         // shared bottleneck, each direction
	Window     int           // per connection; 0 = 256 KiB
	Clients    int           // concurrent downloads sharing the link
	Size       int64         // bytes per download (ignored if Handler is set)
	Handler    http.Handler  // what the server runs; nil = Size zero bytes
}

type Result struct {
	Virtual time.Duration   // simulated time until the last client finished
	Clients []time.Duration // simulated completion time of each client
	Bytes   int64           // bytes delivered server→clients
	Real    time.Duration   // host wall time the simulation took
	CPU     time.Duration   // host CPU time it took
	Alloc   uint64          // bytes it allocated
}

// Transfer runs Spec.Clients concurrent GETs. Virtual time models only the
// network: CPU work takes zero time on the fake clock, so Result.CPU is
// the other half of the cost.
func Transfer(s Spec) (Result, error) {
	var res Result
	if w := max(s.Window, 256<<10); s.Clients < 1 || int64(s.Clients)*int64(w) > MaxInFlight {
		return res, fmt.Errorf("sim: %d clients × %d KiB window could hold more than %d MiB in flight; "+
			"the simulation must fit sumi's 32 MiB budget", s.Clients, w>>10, MaxInFlight>>20)
	}
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	cpu0, real0 := budget.CPU(), time.Now()
	var errs []error
	err := bubble.Run(func() {
		link := &netsim.Link{Latency: s.Latency, BitsPerSec: s.BitsPerSec, Window: s.Window}
		ln := link.Listen()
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
		start := time.Now()
		for i := range s.Clients {
			go func() {
				tr := &http.Transport{DialContext: ln.Dial}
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
		srv.Close()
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
