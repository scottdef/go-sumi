package sim

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"time"

	"sumi/internal/budget"
)

// LinkFlags adds -mbit, -latency and -window to fs: the link of sumi sim,
// sumi tunnel and the Network pane. Call the result once fs is parsed.
func LinkFlags(fs *flag.FlagSet) func() (latency time.Duration, bps int64, window int) {
	mbit := fs.Float64("mbit", 10, "bottleneck rate, Mbit/s each way (0 = unlimited)")
	lat := fs.Duration("latency", 50*time.Millisecond, "one-way latency")
	win := fs.Int("window", 256, "per-connection window, KiB")
	return func() (time.Duration, int64, int) { return *lat, int64(*mbit * 1e6), *win << 10 }
}

// Flags adds the flags of sumi sim to fs. Every front end (the command,
// the tag line's Sim, the Network pane) parses through it, so the same
// flags give the same Spec.
func Flags(fs *flag.FlagSet) func() Spec {
	link := LinkFlags(fs)
	mib := fs.Float64("mib", 10, "MiB per client")
	clients := fs.Int("clients", 1, "concurrent clients sharing the link")
	return func() Spec {
		lat, bps, win := link()
		return Spec{Latency: lat, BitsPerSec: bps, Window: win, Clients: *clients, Size: int64(*mib * (1 << 20))}
	}
}

// Report writes a Result as sumi sim prints it.
func Report(w io.Writer, s Spec, r Result) {
	fmt.Fprintf(w, "link      %g Mbit/s · %v one-way · window %d KiB · %d client(s) × %g MiB\n",
		float64(s.BitsPerSec)/1e6, s.Latency, s.Window>>10, s.Clients, float64(s.Size)/(1<<20))
	fmt.Fprintf(w, "estimate  %v until the last client finished\n", r.Virtual.Round(time.Millisecond))
	if len(r.Clients) > 1 {
		c := slices.Sorted(slices.Values(r.Clients))
		fmt.Fprintf(w, "clients   first %v · median %v · last %v\n", c[0].Round(time.Millisecond),
			c[len(c)/2].Round(time.Millisecond), c[len(c)-1].Round(time.Millisecond))
	}
	fmt.Fprintf(w, "moved     %.1f MiB\n", float64(r.Bytes)/(1<<20))
	fmt.Fprintf(w, "cost      real %v · cpu %v · alloc %.1f MiB · peak RSS %.1f MiB\n",
		r.Real.Round(time.Millisecond), r.CPU.Round(time.Millisecond), float64(r.Alloc)/(1<<20), float64(budget.PeakKiB())/1024)
}

// Throughput turns the samples into Mbit/s per interval: point i covers
// ((i)·Every, (i+1)·Every], and a last, shorter one ends at Virtual.
func (r Result) Throughput() (at []time.Duration, mbit []float64) {
	prev, t := int64(0), time.Duration(0)
	add := func(end time.Duration, b int64) {
		if d := end - t; d > 0 {
			at, mbit = append(at, end), append(mbit, float64(b-prev)*8/d.Seconds()/1e6)
		}
		prev, t = b, end
	}
	for i, b := range r.Samples {
		if end := time.Duration(i+1) * r.Every; end < r.Virtual {
			add(end, b)
		}
	}
	add(r.Virtual, r.Bytes)
	return at, mbit
}
