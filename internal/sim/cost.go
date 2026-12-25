package sim

import (
	"fmt"
	"io"
	"runtime"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
)

// CostResult is what one dry run of a func cost, on both clocks.
type CostResult struct {
	Virtual time.Duration // fake-clock time f took: the policy's own schedule
	Real    time.Duration // host wall time the run took
	CPU     time.Duration // host CPU time it took
	Alloc   uint64        // bytes it allocated
	PeakKiB int64         // the process's resident high-water mark after the run (-1 where unknown)
	GrewKiB int64         // how far the run raised that mark
}

// Cost dry-runs f in a bubble: any sleeps, timers and tickers it uses run
// on the fake clock, so a retry policy that waits five minutes returns at
// once with Virtual = 5m. f's goroutines must all end before Cost returns;
// one blocked forever is a deadlock, which Cost reports as an error, as it
// does a panic in f itself. Cost runs one at a time with Transfer and
// PageLoad, so their host costs don't mix.
func Cost(f func()) (CostResult, error) {
	var res CostResult
	turn <- struct{}{}
	defer func() { <-turn }()
	peak0 := budget.PeakKiB()
	var panicked any
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	cpu0, real0 := budget.CPU(), time.Now()
	err := bubble.Run(func() {
		defer func() { panicked = recover() }()
		start := time.Now()
		f()
		res.Virtual = time.Since(start) // the fake clock: this is what the bubble is for
	})
	res.Real, res.CPU = time.Since(real0), budget.CPU()-cpu0
	runtime.ReadMemStats(&m1)
	res.Alloc = m1.TotalAlloc - m0.TotalAlloc
	res.PeakKiB = budget.PeakKiB()
	if res.PeakKiB >= 0 && peak0 >= 0 {
		res.GrewKiB = res.PeakKiB - peak0
	}
	if err != nil {
		return res, fmt.Errorf("sim: cost: %w", err)
	}
	if panicked != nil {
		return res, fmt.Errorf("sim: cost: panic: %v", panicked)
	}
	return res, nil
}

// Write prints c as sumi prints costs: one text line.
func (c CostResult) Write(w io.Writer) {
	peak := "unknown"
	if c.PeakKiB >= 0 {
		peak = fmt.Sprintf("%.1f MiB (+%d KiB)", float64(c.PeakKiB)/1024, c.GrewKiB)
	}
	fmt.Fprintf(w, "virtual   %v · real %v · cpu %v · alloc %.1f KiB · peak RSS %s\n",
		c.Virtual, c.Real.Round(time.Microsecond), c.CPU.Round(time.Millisecond), float64(c.Alloc)/1024, peak)
}
