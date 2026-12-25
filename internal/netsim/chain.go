package netsim

import "net"

// Path is links in series, the dialing side first: a miniature topology
// such as client → Wi-Fi → WAN → server. Each hop is spliced to the next
// through an in-memory pipe, so every hop keeps its own bottleneck,
// window, noise and meters, as if a proxy joined them, and connections
// that share a *Link contend on that hop.
type Path []*Link

// Chain joins links into a Path.
func Chain(links ...*Link) Path { return Path(links) }

// Splice shapes a→b and b→a through every link in turn until either side
// closes, then closes both. It blocks until every hop has drained.
func (p Path) Splice(a, b net.Conn) { p.splice(a, b, 0) }

func (p Path) splice(a, b net.Conn, tag uint64) {
	if len(p) == 0 {
		p = Path{{}}
	}
	done := make(chan struct{}, len(p)) // channels, not WaitGroup, inside a bubble
	left := a
	for i, l := range p {
		right, next := b, net.Conn(nil)
		if i < len(p)-1 {
			right, next = net.Pipe()
		}
		go func(x, y net.Conn) { l.splice(x, y, tag); done <- struct{}{} }(left, right)
		left = next
	}
	for range p {
		<-done
	}
}

// Pipe returns two in-memory ends joined through the path.
func (p Path) Pipe() (a, b net.Conn) { return p.pipe(0) }

func (p Path) pipe(tag uint64) (a, b net.Conn) {
	a, a2 := net.Pipe()
	b, b2 := net.Pipe()
	go p.splice(a2, b2, tag)
	return a, b
}

// Listen must be called inside the bubble that will use the listener.
func (p Path) Listen() *Listener { return listen(p) }
