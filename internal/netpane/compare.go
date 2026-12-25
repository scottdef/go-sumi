package netpane

import (
	"fmt"
	"net"
	"time"

	"sumi/internal/netsim"
	"sumi/internal/sim"
)

// CompareRow is one profile's estimate beside its measurement.
type CompareRow struct {
	Profile            string
	Estimate, Measured time.Duration
	Diff               float64 // (measured − estimate) / estimate
	Failed             int
	Err                string
}

// DiffText is the difference as a signed percentage.
func (r CompareRow) DiffText() string { return fmt.Sprintf("%+.1f%%", 100*r.Diff) }

// Compare loads one page over a profile: estimated by PageLoad on the fake
// clock, then measured runs times by MeasurePage through a real loopback
// tunnel to upstream (the preview origin's address, which is also the Host
// sent), shaped by the same link. The fastest run counts: a busy host only
// ever adds time. src is the handler the estimate replays.
func Compare(src Source, upstream string, prof Profile, doc string, assets []string, runs int) CompareRow {
	row := CompareRow{Profile: prof.Name}
	s, err := Spec([]string{"-mbit=" + prof.Mbit, "-latency=" + prof.Latency})
	if err != nil {
		row.Err = err.Error()
		return row
	}
	page := sim.Page{Latency: s.Latency, BitsPerSec: s.BitsPerSec, Window: s.Window, Handler: src, Host: upstream, Doc: doc, Assets: assets}
	est, err := sim.PageLoad(page)
	if err != nil {
		row.Err = err.Error()
		return row
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		row.Err = err.Error()
		return row
	}
	link := &netsim.Link{Latency: s.Latency, BitsPerSec: s.BitsPerSec, Window: s.Window}
	forwarding := make(chan struct{})
	go func() { link.Forward(ln, upstream); close(forwarding) }()
	var got sim.PageResult
	for i := range max(runs, 1) {
		r, err := sim.MeasurePage(page, ln.Addr().String())
		if err != nil {
			row.Err = err.Error()
			break
		}
		if i == 0 || r.Virtual < got.Virtual {
			got = r
		}
	}
	ln.Close()
	<-forwarding
	if row.Err != "" {
		return row
	}
	row.Estimate, row.Measured = est.Virtual.Round(10*time.Microsecond), got.Virtual.Round(10*time.Microsecond)
	row.Diff = float64(got.Virtual-est.Virtual) / float64(est.Virtual)
	for _, c := range got.Status {
		if c < 200 || c > 299 {
			row.Failed++
		}
	}
	return row
}
