package x11

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// maxReply bounds one reply's extra data. The largest glass asks for is
// a keyboard map (a few KB) or, in tests, a GetImage of a small window.
const maxReply = 64 << 20

// conn is one connection: requests go out through w under mu; a reader
// goroutine delivers replies to waiting requests by sequence number and
// sends events on events.
type conn struct {
	c     net.Conn
	setup *setupInfo

	mu     sync.Mutex // w, seq, nextID; held across writes
	w      *bufio.Writer
	seq    uint16
	nextID uint32

	// The reader never takes mu: a write can block until the server
	// reads, and the server may be blocked handing the reader a reply.
	wmu     sync.Mutex
	waiting map[uint16]chan reply

	events chan []byte // raw 32-byte events
	done   chan struct{}
	quit   chan struct{} // closed by close, so no send blocks on a reader that left
	once   sync.Once
	err    error // why the reader stopped, once done is closed
}

type reply struct {
	head []byte // the 32-byte header
	data []byte
	err  error
}

var errClosed = errors.New("x11: connection closed")

// handshake sends the setup request and reads the reply.
func handshake(rw io.ReadWriter, authName string, authData []byte) (*setupInfo, error) {
	if _, err := rw.Write(setupRequest(authName, authData)); err != nil {
		return nil, fmt.Errorf("x11: %w", err)
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(rw, head); err != nil {
		return nil, fmt.Errorf("x11: setup: %w", err)
	}
	n := int(le.Uint16(head[6:])) * 4
	if n > maxSetup {
		return nil, fmt.Errorf("%w: %d bytes", errSetup, n)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(rw, data); err != nil {
		return nil, fmt.Errorf("x11: setup: %w", err)
	}
	switch head[0] {
	case 1:
		return parseSetup(data)
	case 0:
		reason := data[:min(int(head[1]), len(data))]
		return nil, fmt.Errorf("x11: the server refused the connection: %s", reason)
	default:
		return nil, errors.New("x11: the server wants more authentication than MIT-MAGIC-COOKIE-1")
	}
}

// newConn takes over c after a successful handshake.
func newConn(c net.Conn, s *setupInfo) *conn {
	x := &conn{c: c, setup: s, w: bufio.NewWriterSize(c, 64<<10), waiting: map[uint16]chan reply{},
		events: make(chan []byte, 256), done: make(chan struct{}), quit: make(chan struct{})}
	go x.read()
	return x
}

// id allocates a resource id.
func (x *conn) id() uint32 {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.nextID++
	// Spread the counter over the mask's bits, low first.
	id, m, n := uint32(0), x.setup.idMask, x.nextID
	for bit := uint32(1); m != 0 && n != 0; bit <<= 1 {
		if m&bit != 0 {
			if n&1 != 0 {
				id |= bit
			}
			n >>= 1
			m &^= bit
		}
	}
	return x.setup.idBase | id
}

// send queues a request; it reaches the server at the next flush.
func (x *conn) send(req []byte, extra ...[]byte) (uint16, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.sendLocked(req, extra...)
}

func (x *conn) sendLocked(req []byte, extra ...[]byte) (uint16, error) {
	select {
	case <-x.done:
		return 0, x.err
	default:
	}
	x.seq++
	if _, err := x.w.Write(req); err != nil {
		return 0, fmt.Errorf("x11: %w", err)
	}
	for _, b := range extra {
		if _, err := x.w.Write(b); err != nil {
			return 0, fmt.Errorf("x11: %w", err)
		}
	}
	return x.seq, nil
}

func (x *conn) flush() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.w.Flush(); err != nil {
		return fmt.Errorf("x11: %w", err)
	}
	return nil
}

// roundTrip sends a request that has a reply and waits for it.
func (x *conn) roundTrip(req []byte) (reply, error) {
	ch := make(chan reply, 1)
	x.mu.Lock()
	seq, err := x.sendLocked(req)
	if err == nil {
		x.wmu.Lock()
		x.waiting[seq] = ch // before the flush, so the reply finds it
		x.wmu.Unlock()
		err = x.w.Flush()
	}
	x.mu.Unlock()
	if err != nil {
		return reply{}, err
	}
	select {
	case r := <-ch:
		return r, r.err
	case <-x.done:
		return reply{}, x.err
	case <-time.After(10 * time.Second):
		return reply{}, errors.New("x11: no reply from the server")
	}
}

// read runs until the connection fails, sorting replies, errors and
// events.
func (x *conn) read() {
	defer close(x.events)
	r := bufio.NewReaderSize(x.c, 32<<10)
	err := func() error {
		for {
			b := make([]byte, 32)
			if _, err := io.ReadFull(r, b); err != nil {
				return err
			}
			switch b[0] {
			case evReply:
				n := int(le.Uint32(b[4:])) * 4
				if n > maxReply || n < 0 {
					return fmt.Errorf("x11: a %d-byte reply", n)
				}
				data := make([]byte, n)
				if _, err := io.ReadFull(r, data); err != nil {
					return err
				}
				x.deliver(le.Uint16(b[2:]), reply{head: b, data: data})
			case evError:
				e := parseError(b)
				x.deliver(e.seq, reply{head: b, err: e})
			default:
				select {
				case x.events <- b:
				case <-x.quit:
				}
			}
		}
	}()
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
		err = errClosed
	}
	x.err = err // read by others only after done is closed
	close(x.done)
}

// deliver hands a reply or error to the request waiting for it; errors
// for requests nobody waits on (sent without a reply) are dropped, as
// glass has no use for them past the first few requests, which wait.
func (x *conn) deliver(seq uint16, r reply) {
	x.wmu.Lock()
	ch := x.waiting[seq]
	delete(x.waiting, seq)
	x.wmu.Unlock()
	if ch != nil {
		ch <- r
	}
}

func (x *conn) close() error {
	var err error
	x.once.Do(func() {
		close(x.quit)
		err = x.c.Close()
	})
	<-x.done
	return err
}
