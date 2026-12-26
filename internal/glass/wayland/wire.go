//go:build linux || freebsd || openbsd || netbsd || dragonfly

package wayland

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"syscall"
)

// ne is the wire's byte order: the host's own (the protocol is local).
var ne = binary.NativeEndian

// maxMsg bounds one message. libwayland's limit is 4096 bytes; a little
// slack costs nothing.
const maxMsg = 1 << 16

var errClosed = errors.New("wayland: connection closed")

// msg builds one request.
type msg struct {
	b   []byte
	fds []int
}

func newMsg(id uint32, op uint16) *msg {
	m := &msg{b: make([]byte, 8, 32)}
	ne.PutUint32(m.b, id)
	ne.PutUint16(m.b[4:], op)
	return m
}

func (m *msg) u32(v uint32) *msg { m.b = ne.AppendUint32(m.b, v); return m }
func (m *msg) i32(v int32) *msg  { return m.u32(uint32(v)) }
func (m *msg) fd(f int) *msg     { m.fds = append(m.fds, f); return m }

// str adds a string: its length with the NUL, the bytes, padding. A NUL
// inside would end it early, so those go; so does anything past 1 KiB,
// to stay inside one message.
func (m *msg) str(s string) *msg {
	s = strings.ReplaceAll(s, "\x00", "")
	if len(s) > 1024 {
		s = s[:1024]
	}
	m.u32(uint32(len(s) + 1))
	m.b = append(m.b, s...)
	m.b = append(m.b, make([]byte, 4-len(s)%4)...)
	return m
}

func (m *msg) bytes() []byte {
	ne.PutUint16(m.b[6:], uint16(len(m.b)))
	return m.b
}

// args reads one event's arguments; a short or malformed one sets bad,
// and the zero values that follow are harmless.
type args struct {
	b   []byte
	bad bool
}

func (a *args) u32() uint32 {
	if len(a.b) < 4 {
		a.bad = true
		return 0
	}
	v := ne.Uint32(a.b)
	a.b = a.b[4:]
	return v
}

func (a *args) i32() int32 { return int32(a.u32()) }

// fixed is a 24.8 fixed-point number.
func (a *args) fixed() float64 { return float64(a.i32()) / 256 }

// arr is a length-prefixed array, padded to 4.
func (a *args) arr() []byte {
	n := a.u32()
	if a.bad || uint64(n) > uint64(len(a.b)) {
		a.bad = true
		return nil
	}
	v := a.b[:n]
	a.b = a.b[min(len(a.b), int(n+3)&^3):]
	return v
}

// str is a string argument without its NUL; null strings are "".
func (a *args) str() string {
	v := a.arr()
	if len(v) == 0 {
		return ""
	}
	if v[len(v)-1] != 0 {
		a.bad = true
		return ""
	}
	return string(v[:len(v)-1])
}

// split takes the first whole message off b: the object, opcode and
// arguments, and what follows. ok is false while the message is not all
// there; err reports a header no compositor would send.
func split(b []byte) (id uint32, op uint16, body, rest []byte, ok bool, err error) {
	if len(b) < 8 {
		return 0, 0, nil, b, false, nil
	}
	id, op = ne.Uint32(b), ne.Uint16(b[4:])
	size := int(ne.Uint16(b[6:]))
	if size < 8 || size%4 != 0 {
		return 0, 0, nil, nil, false, fmt.Errorf("wayland: a %d-byte message", size)
	}
	if len(b) < size {
		return 0, 0, nil, b, false, nil
	}
	return id, op, b[8:size], b[size:], true, nil
}

// handler takes one event for an object. fds pops a received file
// descriptor, for the events that carry one.
type handler func(op uint16, a *args, fds func() (int, bool))

// conn is one connection. Requests are buffered under mu and go out on
// flush; one reader goroutine dispatches events to handlers.
type conn struct {
	c *net.UnixConn

	mu     sync.Mutex
	out    []byte
	outFds []int
	next   uint32

	hmu      sync.Mutex
	handlers map[uint32]handler

	done chan struct{} // closed when the reader stops; err says why
	err  error
	once sync.Once
}

func newConn(c *net.UnixConn) *conn {
	return &conn{c: c, next: 2, handlers: map[uint32]handler{}, done: make(chan struct{})}
}

// newID allocates an object and its event handler. IDs are never reused,
// so a late event for a destroyed object can't reach a new one.
func (x *conn) newID(h handler) uint32 {
	x.mu.Lock()
	id := x.next
	x.next++
	x.mu.Unlock()
	x.on(id, h)
	return id
}

func (x *conn) on(id uint32, h handler) {
	x.hmu.Lock()
	defer x.hmu.Unlock()
	if h == nil {
		delete(x.handlers, id)
	} else {
		x.handlers[id] = h
	}
}

// send queues m. A message carrying descriptors goes out together with
// them in one sendmsg at the next flush.
func (x *conn) send(m *msg) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.out = append(x.out, m.bytes()...)
	x.outFds = append(x.outFds, m.fds...)
}

func (x *conn) flush() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	select {
	case <-x.done:
		return x.err
	default:
	}
	if len(x.out) == 0 {
		return nil
	}
	var oob []byte
	if len(x.outFds) > 0 {
		oob = syscall.UnixRights(x.outFds...)
	}
	_, _, err := x.c.WriteMsgUnix(x.out, oob, nil)
	x.out, x.outFds = x.out[:0], x.outFds[:0]
	if err != nil {
		return fmt.Errorf("wayland: %w", err)
	}
	return nil
}

// read dispatches events until the connection fails or ends.
func (x *conn) read() {
	var fdq []int
	defer func() {
		for _, fd := range fdq {
			syscall.Close(fd)
		}
	}()
	buf := make([]byte, 0, 2*maxMsg)
	oob := make([]byte, syscall.CmsgSpace(28*4))
	pop := func() (int, bool) {
		if len(fdq) == 0 {
			return -1, false
		}
		fd := fdq[0]
		fdq = fdq[1:]
		return fd, true
	}
	for {
		if len(buf) == cap(buf) {
			x.stop(errors.New("wayland: a message too long"))
			return
		}
		n, oobn, _, _, err := x.c.ReadMsgUnix(buf[len(buf):cap(buf)], oob)
		if oobn > 0 {
			fdq = append(fdq, parseRights(oob[:oobn])...)
		}
		buf = buf[:len(buf)+max(n, 0)] // n is -1 with some errors
		rest := buf
		for {
			id, op, body, r, ok, perr := split(rest)
			if perr != nil {
				x.stop(perr)
				return
			}
			if !ok {
				break
			}
			rest = r
			x.hmu.Lock()
			h := x.handlers[id]
			x.hmu.Unlock()
			if h != nil {
				h(op, &args{b: body}, pop)
			}
		}
		buf = buf[:copy(buf, rest)]
		if err != nil {
			x.stop(fmt.Errorf("wayland: %w", err))
			return
		}
	}
}

func parseRights(oob []byte) []int {
	cms, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil
	}
	var fds []int
	for _, cm := range cms {
		if f, err := syscall.ParseUnixRights(&cm); err == nil {
			fds = append(fds, f...)
		}
	}
	return fds
}

// stop records why the connection ended, once, and closes it.
func (x *conn) stop(err error) {
	x.once.Do(func() {
		x.err = err
		x.c.Close()
		close(x.done)
	})
}

func (x *conn) close() error {
	x.flush()
	x.stop(errClosed)
	return nil
}

// fixedToInt is a 24.8 fixed-point position as a whole pixel.
func fixedToInt(f float64) int { return int(math.Floor(f)) }
