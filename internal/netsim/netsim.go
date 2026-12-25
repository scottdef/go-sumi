// Package netsim shapes byte streams with a one-way latency, a shared
// bottleneck rate, a per-connection window, and optional jitter and loss
// drawn from a seeded PCG. Links chain into paths. It uses nothing but package
// time, so the same code shapes a real TCP tunnel on the wall clock, or
// estimates a transfer instantly on a synctest bubble's fake clock.
//
// Inside a bubble, only in-memory connections (Pipe, Listen) may be used:
// a goroutine blocked on real network I/O is never durably blocked, so the
// fake clock would stop.
package netsim

import (
	"cmp"
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const frameSize = 16 << 10

// maxSends caps how often one frame is lost in a row.
const maxSends = 16

// Link is a full-duplex path. Every connection spliced through the same
// *Link shares its bottleneck, so concurrent transfers contend for the rate.
// A Link must not be copied after first use.
type Link struct {
	Latency    time.Duration // one-way propagation delay
	BitsPerSec int64         // bottleneck rate in each direction; 0 = unlimited
	Window     int           // unacknowledged bytes per connection and direction; 0 = 256 KiB

	// Jitter adds up to this much one-way delay to each frame, uniformly
	// at random. Delivery stays in order, as TCP's does, so a late frame
	// holds back the ones behind it.
	Jitter time.Duration
	// Loss is the chance, in [0, 1), that a frame is lost. A lost frame
	// is sent again: it takes the wire twice and arrives a round trip
	// later (fast retransmit). TCP would also shrink its window after a
	// loss; that isn't modeled, so lossy estimates are optimistic.
	Loss float64
	// Seed seeds Jitter and Loss. Each connection and direction draws
	// from its own PCG stream: seeded by Seed and the connection's dial
	// tag (Listener.DialTag), or for untagged connections by the order
	// they first reach the wire.
	Seed uint64

	Up, Down Meter // totals: dialer→listener and listener→dialer
	up, down wire
	wall     *clock // set by Forward, before any traffic: real sockets, so the wall clock
}

func (l *Link) noisy() bool { return l.Jitter > 0 || l.Loss > 0 }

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
	mu      sync.Mutex // held for nanoseconds; never across a sleep
	next    time.Time  // when the wire is next free
	streams uint64     // untagged streams numbered so far
	batch   []*pending // frames that reached the wire at batchAt, not yet placed
	batchAt time.Time
}

// stream is one connection's traffic in one direction on one link: its
// rank when frames tie, and its noise.
type stream struct {
	id  uint64 // the dial tag, or a number given at the first frame; 0 until then
	dir uint64
	rng *rand.Rand
}

// untagged ranks connections dialed without a tag after every tagged one.
const untagged = 1 << 48

func newStream(l *Link, tag, dir uint64) *stream {
	st := &stream{dir: dir}
	if tag != 0 {
		st.id = tag
		if l.noisy() {
			st.rng = rand.New(rand.NewPCG(l.Seed, tag<<1|dir))
		}
	}
	return st
}

type pending struct {
	st     *stream
	n      int
	delay  time.Duration // filled in by place: one-way delay, with noise
	doneAt time.Time     // and when the frame is clocked out
}

// send puts a frame of n bytes on the wire and returns, once it is
// clocked out, when it reaches the far end.
//
// On the fake clock, frames from different connections often reach a
// wire at the same instant, and the goroutine schedule would pick their
// order. So a frame joins the wire's batch for its instant and sleeps one
// nanosecond, by which time every frame of that instant has joined (the
// fake clock only moves when all are blocked); then the batch is placed
// in stream order, with start times from its instant, so nothing drifts.
// A run then depends on the seed alone. Real sockets (Forward) and quiet
// unlimited links, which have no order to keep, are placed at once.
func (w *wire) send(l *Link, n int, st *stream) time.Time {
	p := &pending{st: st, n: n}
	if l.wall != nil || l.BitsPerSec <= 0 && (st.id != 0 || !l.noisy()) {
		w.mu.Lock()
		w.place(l, p, time.Now())
		w.mu.Unlock()
		l.until(p.doneAt)
		if l.wall != nil {
			return time.Now().Add(p.delay)
		}
		return p.doneAt.Add(p.delay)
	}
	now := time.Now()
	w.mu.Lock()
	w.flush(l, now)
	w.batch, w.batchAt = append(w.batch, p), now
	w.mu.Unlock()
	time.Sleep(time.Nanosecond)
	w.mu.Lock()
	w.flush(l, time.Now())
	w.mu.Unlock()
	l.until(p.doneAt)
	return p.doneAt.Add(p.delay)
}

// flush places a batch from an earlier instant: streams by rank, and new
// untagged ones after, in the order they came.
func (w *wire) flush(l *Link, now time.Time) {
	if len(w.batch) == 0 || !now.After(w.batchAt) {
		return
	}
	rank := func(p *pending) uint64 {
		if p.st.id == 0 {
			return math.MaxUint64
		}
		return p.st.id
	}
	slices.SortStableFunc(w.batch, func(a, b *pending) int { return cmp.Compare(rank(a), rank(b)) })
	for _, p := range w.batch {
		w.place(l, p, w.batchAt)
	}
	clear(w.batch)
	w.batch = w.batch[:0]
}

// place reserves the wire for p from time t on and draws its noise.
func (w *wire) place(l *Link, p *pending, t time.Time) {
	st := p.st
	if st.id == 0 && l.noisy() {
		w.streams++
		st.id = untagged + w.streams
		st.rng = rand.New(rand.NewPCG(l.Seed, st.id<<1|st.dir))
	}
	sends := 1
	p.delay = l.Latency
	if r := st.rng; r != nil { // draw in frame order: loss first, then jitter
		for sends < maxSends && l.Loss > 0 && r.Float64() < l.Loss {
			sends++
		}
		p.delay += time.Duration(sends-1) * 2 * l.Latency // each resend comes a round trip later
		if l.Jitter > 0 {
			p.delay += time.Duration(r.Int64N(int64(l.Jitter)))
		}
	}
	if l.BitsPerSec <= 0 {
		p.doneAt = t
		return
	}
	d := time.Duration(int64(p.n*sends) * 8 * int64(time.Second) / l.BitsPerSec)
	start := t
	if w.next.After(start) || l.wall != nil && start.Sub(w.next) < Lag {
		start = w.next
	}
	w.next = start.Add(d)
	p.doneAt = w.next
}

type frame struct {
	b  *[]byte
	at time.Time // arrival time at the far end
}

// bufs recycles frame buffers: a simulated gigabyte should not allocate one.
var bufs = sync.Pool{New: func() any { b := make([]byte, frameSize); return &b }}

// Splice shapes a→b and b→a through l until either side closes, then closes
// both. It blocks until both directions have drained.
func (l *Link) Splice(a, b net.Conn) { l.splice(a, b, 0) }

// splice is Splice for a connection dialed with tag (0 for none).
func (l *Link) splice(a, b net.Conn, tag uint64) {
	done := make(chan struct{}, 2) // channels, not WaitGroup: WaitGroup.Wait is not durably blocking in 1.24
	go func() { l.shape(a, b, &l.up, &l.Up, newStream(l, tag, 0)); done <- struct{}{} }()
	go func() { l.shape(b, a, &l.down, &l.Down, newStream(l, tag, 1)); done <- struct{}{} }()
	<-done
	<-done
}

func (l *Link) shape(src, dst net.Conn, w *wire, m *Meter, st *stream) {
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
			slots <- struct{}{}                  // wait for window space
			frames <- frame{b, w.send(l, n, st)} // clock it onto the bottleneck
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
func (l *Link) Pipe() (a, b net.Conn) { return l.pipe(0) }

func (l *Link) pipe(tag uint64) (a, b net.Conn) {
	a, a2 := net.Pipe()
	b, b2 := net.Pipe()
	go l.splice(a2, b2, tag)
	return a, b
}

// piper is a Link or a Path.
type piper interface {
	pipe(tag uint64) (net.Conn, net.Conn)
}

// Listener is an in-memory net.Listener reached with Dial through a Link
// or a Path.
type Listener struct {
	p     piper
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

// Listen must be called inside the bubble that will use the listener.
func (l *Link) Listen() *Listener { return listen(l) }

func listen(p piper) *Listener {
	return &Listener{p: p, conns: make(chan net.Conn), done: make(chan struct{})}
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
	return ln.DialTag(ctx, 0)
}

// DialTag dials a connection known by tag (1 and up): its noise streams
// are seeded by the link's Seed and the tag, and it ranks by tag when its
// frames tie with others'. A simulation that tags each client gets the
// same run for the same seed, however its goroutines are scheduled.
func (ln *Listener) DialTag(ctx context.Context, tag uint64) (net.Conn, error) {
	a, b := ln.p.pipe(tag)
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
