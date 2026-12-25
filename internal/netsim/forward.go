package netsim

import (
	"net"
	"sync"
	"time"
)

// DialTimeout bounds each upstream dial of Forward.
const DialTimeout = 10 * time.Second

// Forward accepts on ln and splices each connection, shaped by l, to a new
// connection to the address to, so the tunnel relays to that one address and
// nowhere else (PLAN §6). It returns when ln is closed, after closing the
// connections it still holds. Wall clock only: it dials real sockets.
func (l *Link) Forward(ln net.Listener, to string) error {
	l.wall = newClock() // Forward owns l: no traffic runs through it yet
	// The clock must outlive every splice: their last deliveries and acks
	// wait on it. (Wall-clock code: a WaitGroup is fine here.)
	var splices sync.WaitGroup
	defer func() { splices.Wait(); l.wall.close() }()
	var mu sync.Mutex // guards open; never held across I/O
	open := map[net.Conn]bool{}
	track := func(c net.Conn, on bool) {
		mu.Lock()
		if on {
			open[c] = true
		} else {
			delete(open, c)
		}
		mu.Unlock()
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			mu.Lock()
			for c := range open {
				c.Close()
			}
			mu.Unlock()
			return err
		}
		track(c, true)
		splices.Add(1)
		go func() {
			defer splices.Done()
			defer track(c, false)
			u, err := net.DialTimeout("tcp", to, DialTimeout)
			if err != nil {
				c.Close()
				return
			}
			track(u, true)
			defer track(u, false)
			l.Splice(c, u)
		}()
	}
}
