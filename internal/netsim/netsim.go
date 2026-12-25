// Package netsim shapes byte streams with a one-way latency, a shared
// bottleneck rate and a per-connection window. It uses nothing but package
// time, so the same code shapes a real TCP tunnel on the wall clock, or
// estimates a transfer instantly on a synctest bubble's fake clock.
//
// Inside a bubble, only in-memory connections (Pipe, Listen) may be used:
// a goroutine blocked on real network I/O is never durably blocked, so the
// fake clock would stop.
package netsim

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const frameSize = 16 << 10

// Link is a full-duplex path. Every connection spliced through the same
// *Link shares its bottleneck, so concurrent transfers contend for the rate.
// A Link must not be copied after first use.
type Link struct {
	Latency    time.Duration // one-way propagation delay
	BitsPerSec int64         // bottleneck rate in each direction; 0 = unlimited
	Window     int           // unacknowledged bytes per connection and direction; 0 = 256 KiB

	Up, Down Meter // totals: dialer→listener and listener→dialer
	up, down wire
	wall     *clock // set by Forward, before any traffic: real sockets, so the wall clock
}

// until waits until t, on whichever clock l runs.
func (l *Link) until(t time.Time) {
	if l.wall == nil {
		time.Sleep(time.Until(t))
		return
	}
	l.wall.until(t)
}

// Meter counts bytes delivered in one direction. Safe to read while live.
type Meter struct {
	bytes, first, last atomic.Int64 // byte count; first/last delivery in UnixNano
}

func (m *Meter) Bytes() int64 { return m.bytes.Load() }

// Span is the time from the first to the last delivered byte.
func (m *Meter) Span() time.Duration { return time.Duration(m.last.Load() - m.first.Load()) }

func (m *Meter) add(n int, now time.Time) {
	m.first.CompareAndSwap(0, now.UnixNano())
	m.last.Store(now.UnixNano())
	m.bytes.Add(int64(n))
}

// wire is the bottleneck in one direction: a FIFO of transmission slots.
type wire struct {
	mu   sync.Mutex // held for nanoseconds; never across a sleep
	next time.Time  // when the wire is next free
}

// occupy reserves the wire for n bytes and returns once they are clocked out.
func (w *wire) occupy(l *Link, n int, bps int64) {
	if bps <= 0 {
		return
	}
	d := time.Duration(int64(n) * 8 * int64(time.Second) / bps)
	w.mu.Lock()
	start := time.Now()
	if w.next.After(start) || l.wall != nil && start.Sub(w.next) < Lag {
		start = w.next
	}
	w.next = start.Add(d)
	done := w.next
	w.mu.Unlock()
	l.until(done)
}

type frame struct {
	b  *[]byte
	at time.Time // arrival time at the far end
}

// bufs recycles frame buffers: a simulated gigabyte should not allocate one.
var bufs = sync.Pool{New: func() any { b := make([]byte, frameSize); return &b }}

// Splice shapes a→b and b→a through l until either side closes, then closes
// both. It blocks until both directions have drained.
func (l *Link) Splice(a, b net.Conn) {
	done := make(chan struct{}, 2) // channels, not WaitGroup: WaitGroup.Wait is not durably blocking in 1.24
	go func() { l.shape(a, b, &l.up, &l.Up); done <- struct{}{} }()
	go func() { l.shape(b, a, &l.down, &l.Down); done <- struct{}{} }()
	<-done
	<-done
}

func (l *Link) shape(src, dst net.Conn, w *wire, m *Meter) {
	win := l.Window
	if win <= 0 {
		win = 256 << 10
	}
	slots := make(chan struct{}, max(1, win/frameSize)) // the window, in frames
	frames := make(chan frame, cap(slots))
	acks := make(chan time.Time, cap(slots))
	delivered, acked := make(chan struct{}), make(chan struct{})

	go func() { // the acknowledgement frees a window slot one latency after delivery
		for t := range acks {
			l.until(t)
			<-slots
		}
		close(acked)
	}()
	go func() { // propagation: each frame arrives one latency after it left
		broken := false
		for f := range frames {
			l.until(f.at)
			if !broken {
				if _, err := dst.Write(*f.b); err != nil {
					broken = true // far end is gone; keep draining so the sender never wedges
				} else {
					m.add(len(*f.b), time.Now())
				}
			}
			*f.b = (*f.b)[:cap(*f.b)]
			bufs.Put(f.b)
			acks <- time.Now().Add(l.Latency)
		}
		close(acks)
		close(delivered)
	}()

	for {
		b := bufs.Get().(*[]byte)
		n, err := src.Read(*b)
		if n > 0 {
			*b = (*b)[:n]
			slots <- struct{}{}          // wait for window space
			w.occupy(l, n, l.BitsPerSec) // clock the bytes onto the bottleneck
			frames <- frame{b, time.Now().Add(l.Latency)}
		} else {
			bufs.Put(b)
		}
		if err != nil {
			break
		}
	}
	close(frames)
	<-delivered
	dst.Close() // the close arrives after the last byte
	src.Close()
	<-acked
}

// Pipe returns two in-memory ends joined through l.
func (l *Link) Pipe() (a, b net.Conn) {
	a, a2 := net.Pipe()
	b, b2 := net.Pipe()
	go l.Splice(a2, b2)
	return a, b
}

// Listener is an in-memory net.Listener reached through l with Dial.
type Listener struct {
	l     *Link
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

// Listen must be called inside the bubble that will use the listener.
func (l *Link) Listen() *Listener {
	return &Listener{l: l, conns: make(chan net.Conn), done: make(chan struct{})}
}

func (ln *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-ln.conns:
		return c, nil
	case <-ln.done:
		return nil, net.ErrClosed
	}
}

func (ln *Listener) Close() error   { ln.once.Do(func() { close(ln.done) }); return nil }
func (ln *Listener) Addr() net.Addr { return addr{} }

// Dial fits http.Transport.DialContext.
func (ln *Listener) Dial(ctx context.Context, _, _ string) (net.Conn, error) {
	a, b := ln.l.Pipe()
	select {
	case ln.conns <- b:
		return a, nil
	case <-ln.done:
	case <-ctx.Done():
	}
	a.Close()
	b.Close()
	return nil, errors.Join(net.ErrClosed, ctx.Err())
}

type addr struct{}

func (addr) Network() string { return "netsim" }
func (addr) String() string  { return "netsim" }
