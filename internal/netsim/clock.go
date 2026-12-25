package netsim

import (
	"container/heap"
	"runtime"
	"sync"
	"time"
)

// SpinFor is how much of a wall-clock wait is spun out instead of slept.
// Go 1.24's timers on Linux wake up to a millisecond late (epoll's timeout
// is in whole milliseconds), and at LAN rates a 16 KiB frame takes 131 µs:
// with plain sleeps a 1 Gbit/s tunnel ran near 130 Mbit/s.
const SpinFor = 1500 * time.Microsecond

// Lag is how late a wall-clock frame may start and still keep the wire's
// schedule: a start that late is a late wake-up, not an idle wire, and
// resetting the schedule would add every late wake-up to the transfer.
const Lag = 500 * time.Microsecond

// clock wakes a wall-clock link's waiters on time. They block on channels;
// one goroutine sleeps until just before the earliest deadline and spins
// out the rest, so at most one goroutine per link burns CPU, and only while
// a deadline is under SpinFor away. Never used inside a bubble: there the
// fake clock is exact, and a spin would never end.
type clock struct {
	mu   sync.Mutex // guards q; never held across a sleep or channel operation
	q    waiters
	kick chan struct{} // a new waiter may be the earliest
	stop chan struct{}
}

type waiter struct {
	t    time.Time
	wake chan struct{}
}

type waiters []waiter

func (w waiters) Len() int           { return len(w) }
func (w waiters) Less(i, j int) bool { return w[i].t.Before(w[j].t) }
func (w waiters) Swap(i, j int)      { w[i], w[j] = w[j], w[i] }
func (w *waiters) Push(x any)        { *w = append(*w, x.(waiter)) }
func (w *waiters) Pop() any          { o := *w; x := o[len(o)-1]; *w = o[:len(o)-1]; return x }

func newClock() *clock {
	c := &clock{kick: make(chan struct{}, 1), stop: make(chan struct{})}
	go c.run()
	return c
}

// until blocks until t.
func (c *clock) until(t time.Time) {
	if !time.Now().Before(t) {
		return
	}
	w := waiter{t, make(chan struct{})}
	c.mu.Lock()
	heap.Push(&c.q, w)
	c.mu.Unlock()
	select {
	case c.kick <- struct{}{}:
	default:
	}
	<-w.wake
}

func (c *clock) run() {
	for {
		c.mu.Lock()
		var next time.Time
		for len(c.q) > 0 && !time.Now().Before(c.q[0].t) {
			close(heap.Pop(&c.q).(waiter).wake)
		}
		if len(c.q) > 0 {
			next = c.q[0].t
		}
		c.mu.Unlock()
		switch d := time.Until(next); {
		case next.IsZero():
			select {
			case <-c.kick:
			case <-c.stop:
				return
			}
		case d > SpinFor:
			t := time.NewTimer(d - SpinFor)
			select {
			case <-t.C:
			case <-c.kick:
				t.Stop()
			case <-c.stop:
				t.Stop()
				return
			}
		default:
			for time.Now().Before(next) && len(c.kick) == 0 {
				runtime.Gosched()
			}
		}
	}
}

// close stops the clock once nothing waits on it.
func (c *clock) close() { close(c.stop) }

// Wait waits d precisely on the wall clock: slept to within SpinFor, then
// spun out. For a measuring client's own waits (a handshake); never in a
// bubble.
func Wait(d time.Duration) {
	t := time.Now().Add(d)
	if d > SpinFor {
		time.Sleep(d - SpinFor)
	}
	for time.Now().Before(t) {
		runtime.Gosched()
	}
}
