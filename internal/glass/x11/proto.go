package x11

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The client speaks little-endian; the server answers in the same order.
var le = binary.LittleEndian

func pad4(n int) int { return (4 - n%4) % 4 }

// setupRequest is the connection's first message (X11 protocol §8).
func setupRequest(authName string, authData []byte) []byte {
	b := make([]byte, 12, 12+len(authName)+pad4(len(authName))+len(authData)+pad4(len(authData)))
	b[0] = 'l'
	le.PutUint16(b[2:], 11) // protocol 11.0
	le.PutUint16(b[6:], uint16(len(authName)))
	le.PutUint16(b[8:], uint16(len(authData)))
	b = append(b, authName...)
	b = append(b, make([]byte, pad4(len(authName)))...)
	b = append(b, authData...)
	return append(b, make([]byte, pad4(len(authData)))...)
}

type visual struct {
	id                 uint32
	class              uint8
	red, green, blue   uint32
	depth              uint8
	bitsPerPixel, unit uint8 // from the pixmap format for depth
}

type xscreen struct {
	root, colormap, white, black uint32
	width, height                uint16
	rootVisual                   uint32
	rootDepth                    uint8
	visual                       visual // the root visual, with its depth's format
}

// setupInfo is what glass needs from the server's setup reply.
type setupInfo struct {
	idBase, idMask uint32
	maxRequest     int // in 4-byte units
	imageMSBFirst  bool
	minKey, maxKey uint8
	vendor         string
	screens        []xscreen
	formats        map[uint8][2]uint8 // depth → bits per pixel, scanline pad
}

var errSetup = errors.New("x11: bad setup reply")

// MaxSetup bounds the setup reply's extra data.
const maxSetup = 1 << 20

// parseSetup decodes the success reply's data after its 8-byte header.
func parseSetup(b []byte) (*setupInfo, error) {
	if len(b) < 32 {
		return nil, errSetup
	}
	s := &setupInfo{
		idBase: le.Uint32(b[4:]), idMask: le.Uint32(b[8:]),
		maxRequest: int(le.Uint16(b[18:])), imageMSBFirst: b[22] == 1,
		minKey: b[26], maxKey: b[27], formats: map[uint8][2]uint8{},
	}
	vlen, nscreens, nformats := int(le.Uint16(b[16:])), int(b[20]), int(b[21])
	if s.idMask == 0 || s.maxRequest < 4096/4 {
		return nil, fmt.Errorf("%w: id mask %#x, max request %d", errSetup, s.idMask, s.maxRequest)
	}
	p := 32
	if p+vlen+pad4(vlen) > len(b) {
		return nil, errSetup
	}
	s.vendor = string(b[p : p+vlen])
	p += vlen + pad4(vlen)
	if p+8*nformats > len(b) {
		return nil, errSetup
	}
	for i := 0; i < nformats; i++ {
		f := b[p+8*i:]
		s.formats[f[0]] = [2]uint8{f[1], f[2]}
	}
	p += 8 * nformats
	for i := 0; i < nscreens; i++ {
		if p+40 > len(b) {
			return nil, errSetup
		}
		r := b[p:]
		sc := xscreen{root: le.Uint32(r), colormap: le.Uint32(r[4:]), white: le.Uint32(r[8:]), black: le.Uint32(r[12:]),
			width: le.Uint16(r[20:]), height: le.Uint16(r[22:]), rootVisual: le.Uint32(r[32:]), rootDepth: r[38]}
		ndepths := int(r[39])
		p += 40
		for j := 0; j < ndepths; j++ {
			if p+8 > len(b) {
				return nil, errSetup
			}
			depth, nvis := b[p], int(le.Uint16(b[p+2:]))
			p += 8
			if p+24*nvis > len(b) {
				return nil, errSetup
			}
			for k := 0; k < nvis; k++ {
				v := b[p+24*k:]
				if id := le.Uint32(v); id == sc.rootVisual {
					sc.visual = visual{id: id, class: v[4], red: le.Uint32(v[8:]), green: le.Uint32(v[12:]), blue: le.Uint32(v[16:]), depth: depth}
				}
			}
			p += 24 * nvis
		}
		f, ok := s.formats[sc.visual.depth]
		if sc.visual.id == 0 || !ok {
			return nil, fmt.Errorf("%w: screen %d has no root visual or pixmap format", errSetup, i)
		}
		sc.visual.bitsPerPixel, sc.visual.unit = f[0], f[1]
		s.screens = append(s.screens, sc)
	}
	if len(s.screens) == 0 {
		return nil, fmt.Errorf("%w: no screens", errSetup)
	}
	return s, nil
}

// Request opcodes.
const (
	opCreateWindow       = 1
	opMapWindow          = 8
	opInternAtom         = 16
	opChangeProperty     = 18
	opCreateGC           = 55
	opPutImage           = 72
	opGetImage           = 73
	opGetKeyboardMapping = 101
)

// request is a request's bytes: opcode, a data byte, its length in
// 4-byte units, then body padded to 4.
func request(op, data byte, body ...[]byte) []byte {
	n := 4
	for _, p := range body {
		n += len(p)
	}
	n += pad4(n)
	b := make([]byte, 4, n)
	b[0], b[1] = op, data
	le.PutUint16(b[2:], uint16(n/4))
	for _, p := range body {
		b = append(b, p...)
	}
	return append(b, make([]byte, n-len(b))...)
}

func u32s(v ...uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		le.PutUint32(b[4*i:], x)
	}
	return b
}

func u16s(v ...uint16) []byte {
	b := make([]byte, 2*len(v))
	for i, x := range v {
		le.PutUint16(b[2*i:], x)
	}
	return b
}

// Window attribute and event mask bits.
const (
	cwBackPixel = 0x2
	cwEventMask = 0x800

	evKeyPress        = 1 << 0
	evButtonPress     = 1 << 2
	evExposure        = 1 << 15
	evStructureNotify = 1 << 17

	gcGraphicsExposures = 1 << 16
)

func createWindow(wid, parent uint32, w, h uint16, depth uint8, visual, back uint32) []byte {
	return request(opCreateWindow, depth, u32s(wid, parent), u16s(0, 0, w, h, 0, 1), u32s(visual, cwBackPixel|cwEventMask, back,
		evKeyPress|evButtonPress|evExposure|evStructureNotify))
}

func mapWindow(wid uint32) []byte { return request(opMapWindow, 0, u32s(wid)) }

func internAtom(name string) []byte {
	return request(opInternAtom, 0, u16s(uint16(len(name)), 0), []byte(name))
}

// changeProperty replaces prop with data, in format-bit units.
func changeProperty(wid, prop, typ uint32, format uint8, data []byte) []byte {
	return request(opChangeProperty, 0, u32s(wid, prop, typ), []byte{format, 0, 0, 0}, u32s(uint32(len(data)*8/int(format))), data)
}

func createGC(gc, drawable uint32) []byte {
	return request(opCreateGC, 0, u32s(gc, drawable, gcGraphicsExposures, 0))
}

// putImageHeader is a ZPixmap PutImage's header for dataLen bytes.
func putImageHeader(drawable, gc uint32, w, h uint16, x, y int16, depth uint8, dataLen int) []byte {
	n := 24 + dataLen + pad4(dataLen)
	b := make([]byte, 24)
	b[0], b[1] = opPutImage, 2 // ZPixmap
	le.PutUint16(b[2:], uint16(n/4))
	le.PutUint32(b[4:], drawable)
	le.PutUint32(b[8:], gc)
	le.PutUint16(b[12:], w)
	le.PutUint16(b[14:], h)
	le.PutUint16(b[16:], uint16(x))
	le.PutUint16(b[18:], uint16(y))
	b[21] = depth
	return b
}

func getKeyboardMapping(first, count uint8) []byte {
	return request(opGetKeyboardMapping, 0, []byte{first, count, 0, 0})
}

func getImage(drawable uint32, x, y int16, w, h uint16) []byte {
	return request(opGetImage, 2, u32s(drawable), u16s(uint16(x), uint16(y), w, h), u32s(0xffffffff))
}

// Event codes.
const (
	evError           = 0
	evReply           = 1
	evCodeKeyPress    = 2
	evCodeButtonPress = 4
	evCodeExpose      = 12
	evCodeConfigure   = 22
	evCodeClient      = 33
	evCodeMapping     = 34
)

// xevent is a decoded event; only the fields of its kind are set.
type xevent struct {
	code       uint8
	detail     uint8 // keycode, button
	state      uint16
	window     uint32
	x, y, w, h int
	count      int
	msgType    uint32
	data0      uint32
}

// parseEvent decodes a 32-byte event.
func parseEvent(b []byte) xevent {
	e := xevent{code: b[0] & 0x7f, detail: b[1]}
	switch e.code {
	case evCodeKeyPress, evCodeButtonPress:
		e.window = le.Uint32(b[12:])
		e.x, e.y = int(int16(le.Uint16(b[24:]))), int(int16(le.Uint16(b[26:])))
		e.state = le.Uint16(b[28:])
	case evCodeExpose:
		e.window = le.Uint32(b[4:])
		e.x, e.y, e.w, e.h = int(le.Uint16(b[8:])), int(le.Uint16(b[10:])), int(le.Uint16(b[12:])), int(le.Uint16(b[14:]))
		e.count = int(le.Uint16(b[16:]))
	case evCodeConfigure:
		e.window = le.Uint32(b[8:])
		e.x, e.y = int(int16(le.Uint16(b[16:]))), int(int16(le.Uint16(b[18:])))
		e.w, e.h = int(le.Uint16(b[20:])), int(le.Uint16(b[22:]))
	case evCodeClient:
		e.window = le.Uint32(b[4:])
		e.msgType = le.Uint32(b[8:])
		e.data0 = le.Uint32(b[12:])
	}
	return e
}

// xerror is an X protocol error.
type xerror struct {
	code         uint8
	seq          uint16
	value        uint32
	major, minor uint8
}

func (e *xerror) Error() string {
	return fmt.Sprintf("x11: error %d on request %d (opcode %d), value %#x", e.code, e.seq, e.major, e.value)
}

func parseError(b []byte) *xerror {
	return &xerror{code: b[1], seq: le.Uint16(b[2:]), value: le.Uint32(b[4:]), minor: uint8(le.Uint16(b[8:])), major: b[10]}
}

// parseKeymap decodes a GetKeyboardMapping reply's keysyms: per keycode
// from first, n keysyms each.
func parseKeymap(b []byte, per int) ([][]uint32, error) {
	if per <= 0 || per > 64 || len(b)%(4*per) != 0 {
		return nil, fmt.Errorf("x11: keymap of %d bytes, %d per key", len(b), per)
	}
	n := len(b) / (4 * per)
	out := make([][]uint32, n)
	for i := range out {
		out[i] = make([]uint32, per)
		for j := range out[i] {
			out[i][j] = le.Uint32(b[4*(i*per+j):])
		}
	}
	return out, nil
}
