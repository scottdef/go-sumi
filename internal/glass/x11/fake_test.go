package x11

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"math/bits"
	"net"
	"sync"
	"testing"
)

// fakeX is an in-process X server: enough of one to set up, answer the
// requests glass makes, keep the window's pixels, and send events.
type fakeX struct {
	t      testing.TB
	c      net.Conn
	cookie []byte // the cookie it wants; nil wants none

	width, height uint16
	maxReq        uint16
	msb           bool
	depth, bpp    uint8
	pad           uint8
	r, g, b       uint32
	class         uint8
	keymap        [][]uint32
	failAtom      bool // answer InternAtom with an error

	mu       sync.Mutex
	seq      uint16
	atoms    map[string]uint32
	props    map[uint32][]byte
	propType map[uint32]uint32
	wid, gc  uint32
	winW     int
	winH     int
	mapped   bool
	pix      *image.RGBA
	puts     int
	authName string
	authData []byte
}

func newFake(t testing.TB) *fakeX {
	return &fakeX{t: t, width: 1024, height: 768, maxReq: 65535, depth: 24, bpp: 32, pad: 32,
		r: 0xff0000, g: 0xff00, b: 0xff, class: 4,
		keymap: [][]uint32{{'a', 'A'}, {'1', '!'}, {0xff0d, 0}, {0xff09, 0xfe20}, {0xffe1, 0}, {0x010020ac, 0}}, // keycodes 8..13
		atoms:  map[string]uint32{}, props: map[uint32][]byte{}, propType: map[uint32]uint32{}}
}

// start connects a client end to the fake and serves it.
func (f *fakeX) start() net.Conn {
	client, server := net.Pipe()
	f.c = server
	go f.serve()
	return client
}

func (f *fakeX) setupReply(ok bool, reason string) []byte {
	if !ok {
		b := make([]byte, 8)
		b[1] = byte(len(reason))
		data := append([]byte(reason), make([]byte, pad4(len(reason)))...)
		le.PutUint16(b[2:], 11)
		le.PutUint16(b[6:], uint16(len(data)/4))
		return append(b, data...)
	}
	vendor := "fake"
	var d bytes.Buffer
	w := func(v ...any) {
		for _, x := range v {
			binary.Write(&d, le, x)
		}
	}
	w(uint32(1), uint32(0x00400000), uint32(0x001fffff), uint32(0), uint16(len(vendor)), f.maxReq, uint8(1), uint8(2))
	msb := uint8(0)
	if f.msb {
		msb = 1
	}
	w(msb, uint8(0), uint8(32), uint8(32), uint8(8), uint8(8+len(f.keymap)-1), uint32(0))
	d.WriteString(vendor)
	d.Write(make([]byte, pad4(len(vendor))))
	w(uint8(1), uint8(1), uint8(32), [5]byte{}) // depth 1 format
	w(f.depth, f.bpp, f.pad, [5]byte{})         // the visual's format
	w(uint32(0x100), uint32(0x20), uint32(0xffffff), uint32(0), uint32(0), f.width, f.height, uint16(300), uint16(200), uint16(1), uint16(1))
	w(uint32(0x21), uint8(0), uint8(0), f.depth, uint8(1)) // root visual 0x21, one depth
	w(f.depth, uint8(0), uint16(1), uint32(0))
	w(uint32(0x21), f.class, uint8(8), uint16(256), f.r, f.g, f.b, uint32(0))
	b := make([]byte, 8)
	b[0] = 1
	le.PutUint16(b[2:], 11)
	le.PutUint16(b[6:], uint16(d.Len()/4))
	return append(b, d.Bytes()...)
}

func (f *fakeX) serve() {
	defer f.c.Close()
	head := make([]byte, 12)
	if _, err := io.ReadFull(f.c, head); err != nil {
		return
	}
	nl, dl := int(le.Uint16(head[6:])), int(le.Uint16(head[8:]))
	rest := make([]byte, nl+pad4(nl)+dl+pad4(dl))
	if _, err := io.ReadFull(f.c, rest); err != nil {
		return
	}
	f.mu.Lock()
	f.authName, f.authData = string(rest[:nl]), rest[nl+pad4(nl):nl+pad4(nl)+dl]
	f.mu.Unlock()
	if f.cookie != nil && (f.authName != cookieName || !bytes.Equal(f.authData, f.cookie)) {
		f.c.Write(f.setupReply(false, "No protocol specified"))
		return
	}
	f.c.Write(f.setupReply(true, ""))
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(f.c, h); err != nil {
			return
		}
		n := int(le.Uint16(h[2:]))*4 - 4
		body := make([]byte, n)
		if _, err := io.ReadFull(f.c, body); err != nil {
			return
		}
		f.mu.Lock()
		f.seq++
		seq := f.seq
		f.mu.Unlock()
		f.handle(h[0], h[1], body, seq)
	}
}

func (f *fakeX) reply(seq uint16, data1 byte, fixed []byte, extra []byte) {
	b := make([]byte, 32)
	b[0], b[1] = 1, data1
	le.PutUint16(b[2:], seq)
	le.PutUint32(b[4:], uint32(len(extra)/4))
	copy(b[8:], fixed)
	f.c.Write(append(b, extra...))
}

func (f *fakeX) handle(op, data byte, body []byte, seq uint16) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch op {
	case opInternAtom:
		if f.failAtom {
			e := make([]byte, 32)
			e[1] = 11 // BadAlloc
			le.PutUint16(e[2:], seq)
			e[10] = opInternAtom
			f.c.Write(e)
			return
		}
		name := string(body[4 : 4+int(le.Uint16(body))])
		a, ok := f.atoms[name]
		if !ok {
			a = uint32(100 + len(f.atoms))
			f.atoms[name] = a
		}
		f.reply(seq, 0, u32s(a), nil)
	case opGetKeyboardMapping:
		first, count := int(body[0]), int(body[1])
		var syms []uint32
		for k := first; k < first+count; k++ {
			syms = append(syms, f.keymap[k-8]...)
		}
		f.reply(seq, 2, nil, u32s(syms...))
	case opCreateWindow:
		f.wid = le.Uint32(body)
		f.winW, f.winH = int(le.Uint16(body[12:])), int(le.Uint16(body[14:]))
		f.pix = image.NewRGBA(image.Rect(0, 0, f.winW, f.winH))
	case opChangeProperty:
		prop, typ, format := le.Uint32(body[4:]), le.Uint32(body[8:]), int(body[12])
		n := int(le.Uint32(body[16:])) * format / 8
		f.props[prop] = append([]byte(nil), body[20:20+n]...)
		f.propType[prop] = typ
	case opCreateGC:
		f.gc = le.Uint32(body)
	case opMapWindow:
		f.mapped = true
		e := make([]byte, 32)
		e[0] = evCodeExpose
		le.PutUint32(e[4:], f.wid)
		le.PutUint16(e[12:], uint16(f.winW))
		le.PutUint16(e[14:], uint16(f.winH))
		f.c.Write(e)
	case opPutImage:
		f.puts++
		w, h := int(le.Uint16(body[8:])), int(le.Uint16(body[10:]))
		x0, y0 := int(int16(le.Uint16(body[12:]))), int(int16(le.Uint16(body[14:])))
		if data != 2 || body[17] != f.depth || le.Uint32(body) != f.wid || le.Uint32(body[4:]) != f.gc {
			f.t.Errorf("PutImage: format %d depth %d drawable %#x gc %#x", data, body[17], le.Uint32(body), le.Uint32(body[4:]))
			return
		}
		px := body[20:]
		bpp := int(f.bpp) / 8
		row := w * bpp
		row += (int(f.pad)/8 - row%(int(f.pad)/8)) % (int(f.pad) / 8)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var v uint32
				for k := 0; k < bpp; k++ {
					s := 8 * k
					if f.msb {
						s = 8 * (bpp - 1 - k)
					}
					v |= uint32(px[y*row+x*bpp+k]) << s
				}
				f.pix.SetRGBA(x0+x, y0+y, color.RGBA{unchannel(v, f.r), unchannel(v, f.g), unchannel(v, f.b), 255})
			}
		}
	default:
		e := make([]byte, 32)
		e[1] = 1 // BadRequest
		le.PutUint16(e[2:], seq)
		e[10] = op
		f.c.Write(e)
	}
}

// unchannel reads a channel's value back out of a pixel, scaled to 8 bits
// with the low bits left zero.
func unchannel(v, mask uint32) uint8 {
	shift := bits.TrailingZeros32(mask)
	width := bits.OnesCount32(mask >> shift)
	c := (v & mask) >> shift
	if width < 8 {
		return uint8(c << (8 - width))
	}
	return uint8(c >> (width - 8))
}

// event sends a 32-byte event.
func (f *fakeX) event(code byte, fill func(b []byte)) {
	b := make([]byte, 32)
	b[0] = code
	f.mu.Lock()
	le.PutUint16(b[2:], f.seq)
	fill(b)
	f.mu.Unlock()
	f.c.Write(b)
}
