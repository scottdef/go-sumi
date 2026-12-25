//go:build goexperiment.synctest

package sim

import (
	"flag"
	"io"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, args ...string) Spec {
	t.Helper()
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	spec := Flags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return spec()
}

func estimate(t *testing.T, s Spec) string {
	t.Helper()
	r, err := Transfer(s)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	Estimate(&b, s, r)
	return b.String()
}

// T4.4's Accept: the same seed gives byte-identical reports, for a
// topology of shared, noisy hops; another seed gives another.
func TestSeededReports(t *testing.T) {
	args := []string{"-mbit", "50", "-latency", "3ms", "-jitter", "4ms", "-loss", "2",
		"-hop", "mbit=20,latency=30ms,window=512,jitter=10ms,loss=1",
		"-hop", "mbit=100,latency=10ms", "-clients", "8", "-mib", "1", "-seed", "7"}
	s := parse(t, args...)
	first := estimate(t, s)
	for range 3 { // a stress run of 30 at GOMAXPROCS 1–20 and -race found no difference
		if got := estimate(t, s); got != first {
			t.Fatalf("seed 7 reported\n%s\nthen\n%s", first, got)
		}
	}
	s.Seed = 8
	if other := estimate(t, s); other == first {
		t.Fatalf("seeds 7 and 8 gave the same report:\n%s", first)
	}
	for _, want := range []string{
		"link      50 Mbit/s · 3ms one-way · window 256 KiB · jitter 4ms · loss 2% · 8 client(s) × 1 MiB\n",
		"via       20 Mbit/s · 30ms one-way · window 512 KiB · jitter 10ms · loss 1%\n",
		"via       100 Mbit/s · 10ms one-way · window 256 KiB\n",
		"seed      7 (a loss costs a resend and a round trip; TCP's window cut is not modeled)\n",
		"moved     8.0 MiB\n",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("report lacks %q:\n%s", want, first)
		}
	}
	t.Logf("\n%s", first)
}

// Without hops or noise the report is what it always was (the bytes
// T4.3's binary printed for smoke.sh's flags).
func TestPlainReportUnchanged(t *testing.T) {
	s := parse(t, "-mbit", "20", "-latency", "40ms", "-window", "256", "-clients", "4", "-mib", "5")
	want := "link      20 Mbit/s · 40ms one-way · window 256 KiB · 4 client(s) × 5 MiB\n" +
		"estimate  8.469s until the last client finished\n"
	if got := estimate(t, s); !strings.HasPrefix(got, want) || strings.Contains(got, "via") || strings.Contains(got, "seed") {
		t.Fatalf("report:\n%s", got)
	}
}

// A slow hop behind a fast link sets the pace.
func TestHopBottleneck(t *testing.T) {
	r, err := Transfer(Spec{Latency: time.Millisecond, BitsPerSec: 100e6, Window: 1 << 20, Clients: 1, Size: 1 << 20,
		Hops: []Hop{{Latency: 20 * time.Millisecond, BitsPerSec: 1e6, Window: 1 << 20}}})
	if err != nil {
		t.Fatal(err)
	}
	wire := time.Duration(float64(1<<20) * 8 / 1e6 * float64(time.Second))
	if r.Virtual < wire || r.Virtual > wire+wire/50 {
		t.Fatalf("1 MiB behind a 1 Mbit/s hop: %v, wire time alone %v", r.Virtual, wire)
	}
}

func TestHopFlags(t *testing.T) {
	s := parse(t, "-hop", "mbit=100,latency=5ms,window=512,jitter=1ms,loss=0.5", "-hop", "latency=2ms", "-loss", "1", "-jitter", "2ms", "-seed", "9")
	want := []Hop{
		{Latency: 5 * time.Millisecond, BitsPerSec: 100e6, Window: 512 << 10, Jitter: time.Millisecond, Loss: 0.005},
		{Latency: 2 * time.Millisecond, BitsPerSec: 10e6, Window: 256 << 10},
	}
	if len(s.Hops) != 2 || s.Hops[0] != want[0] || s.Hops[1] != want[1] || s.Loss != 0.01 || s.Jitter != 2*time.Millisecond || s.Seed != 9 {
		t.Fatalf("spec %+v", s)
	}
	for _, bad := range []string{"mbit", "mbit=x", "speed=3", "latency=3"} {
		fs := flag.NewFlagSet("sim", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		Flags(fs)
		if err := fs.Parse([]string{"-hop", bad}); err == nil {
			t.Errorf("-hop %q parsed", bad)
		}
	}
}

func TestRefusals(t *testing.T) {
	for name, s := range map[string]Spec{
		"loss 100%":     {Clients: 1, Loss: 1},
		"hop loss":      {Clients: 1, Hops: []Hop{{Loss: -0.1}}},
		"hops' windows": {Clients: 16, Window: 512 << 10, Hops: []Hop{{Window: 1 << 20}}}, // 16 × 1.5 MiB
		"no clients":    {Clients: 0},
	} {
		if _, err := Transfer(s); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
