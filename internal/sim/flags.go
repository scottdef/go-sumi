package sim

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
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
	jitter := fs.Duration("jitter", 0, "up to this much extra one-way delay per frame, at random")
	loss := fs.Float64("loss", 0, "`percent` of frames lost and sent again")
	seed := fs.Uint64("seed", 1, "seeds jitter and loss: the same seed gives the same estimate")
	var hops hopList
	fs.Var(&hops, "hop", "another link toward the server, repeatable; a `spec` is mbit=N,latency=D[,window=KiB][,jitter=D][,loss=%]")
	return func() Spec {
		lat, bps, win := link()
		return Spec{Latency: lat, BitsPerSec: bps, Window: win, Jitter: *jitter, Loss: *loss / 100, Seed: *seed,
			Hops: hops, Clients: *clients, Size: int64(*mib * (1 << 20))}
	}
}

// hopList is -hop: each value is one Hop.
type hopList []Hop

func (h *hopList) String() string { return "" }

func (h *hopList) Set(v string) error {
	hop := Hop{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: 256 << 10}
	for _, kv := range strings.Split(v, ",") {
		k, val, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if !ok {
			return fmt.Errorf("%q: want key=value", kv)
		}
		var err error
		switch k {
		case "mbit":
			var f float64
			f, err = strconv.ParseFloat(val, 64)
			hop.BitsPerSec = int64(f * 1e6)
		case "latency":
			hop.Latency, err = time.ParseDuration(val)
		case "window":
			var n int
			n, err = strconv.Atoi(val)
			hop.Window = n << 10
		case "jitter":
			hop.Jitter, err = time.ParseDuration(val)
		case "loss":
			var f float64
			f, err = strconv.ParseFloat(val, 64)
			hop.Loss = f / 100
		default:
			return fmt.Errorf("%q: keys are mbit, latency, window, jitter and loss", k)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", k, errors.Unwrap(err))
		}
	}
	*h = append(*h, hop)
	return nil
}

// noise describes a link's jitter and loss for the report, or "".
func noise(jitter time.Duration, loss float64) string {
	s := ""
	if jitter > 0 {
		s += " · jitter " + jitter.String()
	}
	if loss > 0 {
		s += " · loss " + strconv.FormatFloat(loss*100, 'g', -1, 64) + "%"
	}
	return s
}

// Report writes a Result as sumi sim prints it: the Estimate, then what
// it cost on this machine.
func Report(w io.Writer, s Spec, r Result) {
	Estimate(w, s, r)
	fmt.Fprintf(w, "cost      real %v · cpu %v · alloc %.1f MiB · peak RSS %.1f MiB\n",
		r.Real.Round(time.Millisecond), r.CPU.Round(time.Millisecond), float64(r.Alloc)/(1<<20), float64(budget.PeakKiB())/1024)
}

// Estimate writes the network half of the report: it depends only on the
// Spec, so the same spec and seed give the same bytes.
func Estimate(w io.Writer, s Spec, r Result) {
	fmt.Fprintf(w, "link      %g Mbit/s · %v one-way · window %d KiB%s · %d client(s) × %g MiB\n",
		float64(s.BitsPerSec)/1e6, s.Latency, s.Window>>10, noise(s.Jitter, s.Loss), s.Clients, float64(s.Size)/(1<<20))
	noisy := s.Jitter > 0 || s.Loss > 0
	for _, h := range s.Hops {
		fmt.Fprintf(w, "via       %g Mbit/s · %v one-way · window %d KiB%s\n",
			float64(h.BitsPerSec)/1e6, h.Latency, h.Window>>10, noise(h.Jitter, h.Loss))
		noisy = noisy || h.Jitter > 0 || h.Loss > 0
	}
	if noisy {
		fmt.Fprintf(w, "seed      %d (a loss costs a resend and a round trip; TCP's window cut is not modeled)\n", s.Seed)
	}
	fmt.Fprintf(w, "estimate  %v until the last client finished\n", r.Virtual.Round(time.Millisecond))
	if len(r.Clients) > 1 {
		c := slices.Sorted(slices.Values(r.Clients))
		fmt.Fprintf(w, "clients   first %v · median %v · last %v\n", c[0].Round(time.Millisecond),
			c[len(c)/2].Round(time.Millisecond), c[len(c)-1].Round(time.Millisecond))
	}
	fmt.Fprintf(w, "moved     %.1f MiB\n", float64(r.Bytes)/(1<<20))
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
