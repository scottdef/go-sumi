//go:build goexperiment.synctest

package netsim

import (
	"io"
	"math"
	"testing"
	"testing/synctest"
	"time"
)

const MiB = 1 << 20

// send pushes n bytes a→b through one Pipe and returns when b sees EOF.
func send(l *Link, n int64) time.Duration {
	a, b := l.Pipe()
	t0 := time.Now()
	go func() { io.CopyN(a, zero{}, n); a.Close() }()
	io.Copy(io.Discard, b)
	b.Close()
	return time.Since(t0)
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func near(t *testing.T, what string, got, want time.Duration, tol float64) {
	t.Helper()
	if math.Abs(float64(got-want)) > tol*float64(want) {
		t.Errorf("%s: %v, want %v ±%.0f%%", what, got, want, tol*100)
	} else {
		t.Logf("%s: %v (model %v)", what, got, want)
	}
}

func TestBandwidthBound(t *testing.T) {
	synctest.Run(func() {
		l := &Link{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: 1 * MiB}
		got := send(l, 10*MiB)
		want := time.Duration(10*MiB*8*1e9/10e6) + l.Latency // serialization + one propagation
		near(t, "10 MiB @ 10 Mbit/s", got, want, 0.01)
		if l.Up.Bytes() != 10*MiB {
			t.Errorf("metered %d bytes", l.Up.Bytes())
		}
	})
}

func TestWindowBound(t *testing.T) {
	synctest.Run(func() {
		l := &Link{Latency: 50 * time.Millisecond, BitsPerSec: 1e9, Window: 256 << 10}
		got := send(l, 10*MiB)
		rtt := 2 * l.Latency
		want := time.Duration(float64(10*MiB) / float64(l.Window) * float64(rtt)) // window/RTT throughput
		near(t, "10 MiB, 256 KiB window, 100 ms RTT", got, want, 0.05)
	})
}

func TestSharedBottleneck(t *testing.T) {
	synctest.Run(func() {
		l := &Link{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: 1 * MiB}
		ch := make(chan time.Duration)
		for range 4 {
			go func() { ch <- send(l, 10*MiB/4) }()
		}
		var first, last time.Duration = time.Hour, 0
		for range 4 {
			d := <-ch
			first, last = min(first, d), max(last, d)
		}
		near(t, "4 × 2.5 MiB sharing 10 Mbit/s, last", last, time.Duration(10*MiB*8*1e9/10e6)+l.Latency, 0.02)
		if first < last*9/10 {
			t.Errorf("unfair sharing: first done at %v, last at %v", first, last)
		}
	})
}
