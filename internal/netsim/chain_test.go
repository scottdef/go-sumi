//go:build goexperiment.synctest

package netsim

import (
	"bytes"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

type pipeEnds interface{ Pipe() (net.Conn, net.Conn) }

// sendVia pushes n bytes a→b and returns when b sees EOF.
func sendVia(p pipeEnds, n int64) time.Duration {
	a, b := p.Pipe()
	t0 := time.Now()
	go func() { io.CopyN(a, zero{}, n); a.Close() }()
	io.Copy(io.Discard, b)
	b.Close()
	return time.Since(t0)
}

// A fast hop then a slow one: the slow hop's wire is busy from the moment
// the first frame reaches it, so the time is exact.
func TestChainExact(t *testing.T) {
	synctest.Run(func() {
		fast := &Link{Latency: time.Millisecond, BitsPerSec: 100e6, Window: MiB}
		slow := &Link{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: MiB}
		got := sendVia(Chain(fast, slow), 10*MiB)
		frame := func(bps int64) time.Duration { return time.Duration(frameSize * 8 * int64(time.Second) / bps) }
		want := frame(100e6) + fast.Latency + // the first frame crosses the fast hop
			640*frame(10e6) + slow.Latency // then the slow wire never idles
		if got != want {
			t.Fatalf("10 MiB over 100 Mbit/1 ms then 10 Mbit/50 ms: %v, want exactly %v", got, want)
		}
		if fast.Up.Bytes() != 10*MiB || slow.Up.Bytes() != 10*MiB {
			t.Fatalf("meters: fast %d, slow %d", fast.Up.Bytes(), slow.Up.Bytes())
		}
	})
}

func TestChainLatenciesAdd(t *testing.T) {
	synctest.Run(func() {
		p := Chain(&Link{Latency: time.Millisecond}, &Link{Latency: 10 * time.Millisecond}, &Link{Latency: 20 * time.Millisecond})
		a, b := p.Pipe()
		t0 := time.Now()
		go a.Write([]byte("ping"))
		buf := make([]byte, 4)
		io.ReadFull(b, buf)
		if d := time.Since(t0); d != 31*time.Millisecond {
			t.Fatalf("one-way across 1+10+20 ms: %v", d)
		}
		go b.Write([]byte("pong")) // and the way back
		t1 := time.Now()
		io.ReadFull(a, buf)
		if d := time.Since(t1); d != 31*time.Millisecond || string(buf) != "pong" {
			t.Fatalf("back: %v %q", d, buf)
		}
		a.Close()
		b.Close()
	})
}

func TestChainListener(t *testing.T) {
	synctest.Run(func() {
		ln := Chain(&Link{Latency: 5 * time.Millisecond}, &Link{Latency: 7 * time.Millisecond}).Listen()
		defer ln.Close()
		go func() {
			c, err := ln.Accept()
			if err == nil {
				io.Copy(c, c) // echo
				c.Close()
			}
		}()
		t0 := time.Now()
		c, err := ln.Dial(t.Context(), "", "")
		if err != nil {
			t.Fatal(err)
		}
		c.Write([]byte("x"))
		io.ReadFull(c, make([]byte, 1))
		if d := time.Since(t0); d != 24*time.Millisecond {
			t.Fatalf("echo round trip over 5+7 ms: %v", d)
		}
		c.Close()
	})
}

// The bytes arrive intact and in order however the noise falls.
func TestNoiseKeepsOrder(t *testing.T) {
	synctest.Run(func() {
		p := Chain(
			&Link{Latency: 10 * time.Millisecond, BitsPerSec: 50e6, Jitter: 30 * time.Millisecond, Loss: 0.2, Seed: 3},
			&Link{Latency: 20 * time.Millisecond, BitsPerSec: 20e6, Jitter: 5 * time.Millisecond, Loss: 0.05, Seed: 4},
		)
		want := make([]byte, 3*MiB+123)
		for i := range want {
			want[i] = byte(i % 251)
		}
		a, b := p.Pipe()
		go func() { a.Write(want); a.Close() }()
		got, _ := io.ReadAll(b)
		b.Close()
		if !bytes.Equal(got, want) {
			t.Fatalf("got %d bytes, want %d, equal %v", len(got), len(want), bytes.Equal(got, want))
		}
	})
}

func noisy(seed uint64) time.Duration {
	var d time.Duration
	synctest.Run(func() {
		l := &Link{Latency: 25 * time.Millisecond, BitsPerSec: 20e6, Window: 512 << 10,
			Jitter: 15 * time.Millisecond, Loss: 0.03, Seed: seed}
		ch := make(chan time.Duration)
		for range 4 { // four connections share the link
			go func() { ch <- sendVia(l, 2*MiB) }()
		}
		for range 4 {
			d = max(d, <-ch)
		}
	})
	return d
}

func noisyChain(seed uint64) time.Duration {
	var d time.Duration
	synctest.Run(func() {
		p := Chain(
			&Link{Latency: 3 * time.Millisecond, BitsPerSec: 50e6, Jitter: 4 * time.Millisecond, Loss: 0.02, Seed: seed},
			&Link{Latency: 30 * time.Millisecond, BitsPerSec: 20e6, Window: 512 << 10, Jitter: 10 * time.Millisecond, Loss: 0.01, Seed: seed + 1},
		)
		ch := make(chan time.Duration)
		for range 8 {
			go func() { ch <- sendVia(p, MiB) }()
		}
		for range 8 {
			d = max(d, <-ch)
		}
	})
	return d
}

// The same seed gives the same run, to the nanosecond, however the
// scheduler orders goroutines that tie; another seed gives another.
func TestNoiseSeeded(t *testing.T) {
	for name, run := range map[string]func(uint64) time.Duration{"link": noisy, "chain": noisyChain} {
		first := run(42)
		for range 5 { // a stress run of 30 at GOMAXPROCS 1–20 and -race found no difference
			if d := run(42); d != first {
				t.Fatalf("%s: seed 42 gave %v, then %v", name, first, d)
			}
		}
		if run(43) == first {
			t.Fatalf("%s: seeds 42 and 43 gave the same %v", name, first)
		}
		t.Logf("%s, seed 42: %v", name, first)
	}
}

// Loss costs its resends on the wire: about p/(1-p) more bytes.
func TestLossCost(t *testing.T) {
	synctest.Run(func() {
		base := sendVia(&Link{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: MiB}, 10*MiB)
		got := sendVia(&Link{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: MiB, Loss: 0.05, Seed: 1}, 10*MiB)
		wire := base - 50*time.Millisecond
		want := 50*time.Millisecond + time.Duration(float64(wire)*(1+0.05/0.95))
		near(t, "10 MiB at 10 Mbit/s with 5% loss", got, want, 0.01)
	})
}

// Jitter delays a frame by [0, Jitter), never less than the latency.
func TestJitterBounds(t *testing.T) {
	synctest.Run(func() {
		l := &Link{Latency: 10 * time.Millisecond, Jitter: 8 * time.Millisecond, Seed: 9}
		seen := map[time.Duration]bool{}
		for range 20 {
			a, b := l.Pipe()
			t0 := time.Now()
			go a.Write([]byte("x"))
			io.ReadFull(b, make([]byte, 1))
			d := time.Since(t0)
			if d < l.Latency || d >= l.Latency+l.Jitter {
				t.Fatalf("delay %v outside [10ms, 18ms)", d)
			}
			seen[d] = true
			a.Close()
			b.Close()
		}
		if len(seen) < 10 {
			t.Fatalf("20 connections saw only %d distinct delays", len(seen))
		}
	})
}
