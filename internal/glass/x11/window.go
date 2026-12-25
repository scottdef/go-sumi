package x11

import (
	"errors"
	"fmt"
	"image"
	"math/bits"
	"net"
	"os"
	"sync"
	"unicode/utf8"

	"sumi/internal/glass/screen"
)

// Window is a glass window on an X server.
type Window struct {
	x      *conn
	scr    xscreen
	wid    uint32
	gc     uint32
	atoms  map[string]uint32
	keymap [][]uint32
	events chan screen.Event

	mu   sync.Mutex
	w, h int
	buf  []byte // PutImage scratch, reused
}

var _ screen.Screen = (*Window)(nil)

// Open connects to display ("" for $DISPLAY) and maps a w×h window
// titled title.
func Open(display, title string, w, h int) (*Window, error) {
	if display == "" {
		display = os.Getenv("DISPLAY")
	}
	if display == "" {
		return nil, errors.New("x11: DISPLAY is not set")
	}
	d, err := parseDisplay(display)
	if err != nil {
		return nil, err
	}
	c, err := d.dial()
	if err != nil {
		return nil, err
	}
	data, err := cookie(d, c.RemoteAddr())
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("x11: Xauthority: %w", err)
	}
	name := ""
	if data != nil {
		name = cookieName
	}
	return openOn(c, d.screen, name, data, title, w, h)
}

// openOn does Open's work on a connected socket.
func openOn(nc net.Conn, screenNum int, authName string, authData []byte, title string, w, h int) (*Window, error) {
	s, err := handshake(nc, authName, authData)
	if err != nil {
		nc.Close()
		return nil, err
	}
	if screenNum >= len(s.screens) {
		nc.Close()
		return nil, fmt.Errorf("x11: no screen %d", screenNum)
	}
	x := newConn(nc, s)
	win := &Window{x: x, scr: s.screens[screenNum], atoms: map[string]uint32{}, events: make(chan screen.Event, 64)}
	if err := win.setUp(title, w, h); err != nil {
		x.close()
		return nil, err
	}
	go win.translate()
	return win, nil
}

func (win *Window) setUp(title string, w, h int) error {
	v := win.scr.visual
	if v.class != 4 && v.class != 5 { // TrueColor, DirectColor
		return fmt.Errorf("x11: the root visual is class %d, not true colour", v.class)
	}
	switch v.bitsPerPixel {
	case 16, 24, 32:
	default:
		return fmt.Errorf("x11: %d bits per pixel is not supported", v.bitsPerPixel)
	}
	w, h = min(max(w, 1), 16384), min(max(h, 1), 16384)
	win.w, win.h = w, h
	x := win.x
	for _, a := range []string{"WM_PROTOCOLS", "WM_DELETE_WINDOW", "_NET_WM_NAME", "UTF8_STRING"} {
		r, err := x.roundTrip(internAtom(a))
		if err != nil {
			return err
		}
		win.atoms[a] = le.Uint32(r.head[8:])
	}
	minK, maxK := x.setup.minKey, x.setup.maxKey
	if maxK >= minK && minK >= 8 {
		r, err := x.roundTrip(getKeyboardMapping(minK, maxK-minK+1))
		if err != nil {
			return err
		}
		if win.keymap, err = parseKeymap(r.data, int(r.head[1])); err != nil {
			return err
		}
	}
	win.wid, win.gc = x.id(), x.id()
	x.send(createWindow(win.wid, win.scr.root, uint16(w), uint16(h), 0, 0, win.scr.white))
	win.SetTitle(title)
	x.send(changeProperty(win.wid, win.atoms["WM_PROTOCOLS"], 4 /* ATOM */, 32, u32s(win.atoms["WM_DELETE_WINDOW"])))
	x.send(createGC(win.gc, win.wid))
	x.send(mapWindow(win.wid))
	return x.flush()
}

// SetTitle sets WM_NAME (Latin-1 by the protocol, so non-Latin-1
// characters become '?') and _NET_WM_NAME (UTF-8).
func (win *Window) SetTitle(title string) {
	latin := make([]byte, 0, len(title))
	for _, r := range title {
		if r > 0xff {
			r = '?'
		}
		latin = append(latin, byte(r))
	}
	if !utf8.ValidString(title) {
		title = string(latin)
	}
	win.x.send(changeProperty(win.wid, 39 /* WM_NAME */, 31 /* STRING */, 8, latin))
	win.x.send(changeProperty(win.wid, win.atoms["_NET_WM_NAME"], win.atoms["UTF8_STRING"], 8, []byte(title)))
}

// Size is the window's current size.
func (win *Window) Size() (int, int) {
	win.mu.Lock()
	defer win.mu.Unlock()
	return win.w, win.h
}

func (win *Window) Events() <-chan screen.Event { return win.events }
func (win *Window) Flush() error                { return win.x.flush() }
func (win *Window) Close() error                { return win.x.close() }

// Draw sends strip as ZPixmap PutImage requests, as many rows to each as
// the server's maximum request length allows.
func (win *Window) Draw(strip *image.RGBA) error {
	win.mu.Lock()
	defer win.mu.Unlock()
	r := strip.Rect.Intersect(image.Rect(0, 0, win.w, win.h))
	if r.Empty() {
		return nil
	}
	v := win.scr.visual
	bpp := int(v.bitsPerPixel) / 8
	pad := max(int(v.unit), 8) / 8
	row := r.Dx() * bpp
	row += (pad - row%pad) % pad
	maxData := (win.x.setup.maxRequest - 6) * 4
	rows := max(1, maxData/row)
	if row > maxData {
		return fmt.Errorf("x11: a %d-byte row exceeds the server's request size", row)
	}
	for y := r.Min.Y; y < r.Max.Y; y += rows {
		n := min(rows, r.Max.Y-y)
		size := n * row
		if cap(win.buf) < size {
			win.buf = make([]byte, size)
		}
		buf := win.buf[:size]
		clear(buf)
		for j := 0; j < n; j++ {
			src := strip.Pix[strip.PixOffset(r.Min.X, y+j):strip.PixOffset(r.Max.X, y+j)]
			encode(buf[j*row:j*row+r.Dx()*bpp], src, v, win.x.setup.imageMSBFirst)
		}
		hdr := putImageHeader(win.wid, win.gc, uint16(r.Dx()), uint16(n), int16(r.Min.X), int16(y), v.depth, size)
		if _, err := win.x.send(hdr, buf, make([]byte, pad4(size))); err != nil {
			return err
		}
	}
	return nil
}

// encode writes RGBA pixels in the visual's layout: each channel's top
// bits under its mask, in the server's byte order.
func encode(dst, src []byte, v visual, msb bool) {
	bpp := int(v.bitsPerPixel) / 8
	if bpp == 4 && v.red == 0xff0000 && v.green == 0xff00 && v.blue == 0xff && !msb {
		for i, j := 0, 0; i+3 < len(src); i, j = i+4, j+4 {
			dst[j], dst[j+1], dst[j+2], dst[j+3] = src[i+2], src[i+1], src[i], 0
		}
		return
	}
	for i, j := 0, 0; i+3 < len(src); i, j = i+4, j+bpp {
		p := channel(src[i], v.red) | channel(src[i+1], v.green) | channel(src[i+2], v.blue)
		for k := 0; k < bpp; k++ {
			s := 8 * k
			if msb {
				s = 8 * (bpp - 1 - k)
			}
			dst[j+k] = byte(p >> s)
		}
	}
}

// channel puts the top bits of c under mask.
func channel(c byte, mask uint32) uint32 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	width := bits.OnesCount32(mask >> shift)
	v := uint32(c)
	if width < 8 {
		v >>= 8 - width
	} else {
		v <<= width - 8
	}
	return (v << shift) & mask
}

// emit sends e unless the window is closing, when nobody may read.
func (win *Window) emit(e screen.Event) {
	select {
	case win.events <- e:
	case <-win.x.quit:
	}
}

// translate turns X events into screen events until the connection ends.
func (win *Window) translate() {
	defer close(win.events)
	for b := range win.x.events {
		e := parseEvent(b)
		switch e.code {
		case evCodeKeyPress:
			if k, ok := win.key(e.detail, e.state); ok {
				win.emit(screen.Event{Kind: screen.KeyPress, Key: k})
			}
		case evCodeButtonPress:
			switch e.detail {
			case 4, 5: // the wheel
				dy := 1
				if e.detail == 4 {
					dy = -1
				}
				win.emit(screen.Event{Kind: screen.Scroll, X: e.x, Y: dy})
			default:
				win.emit(screen.Event{Kind: screen.Click, X: e.x, Y: e.y, Button: int(e.detail)})
			}
		case evCodeExpose:
			win.emit(screen.Event{Kind: screen.Expose, X: e.x, Y: e.y, W: e.w, H: e.h})
		case evCodeConfigure:
			if e.window != win.wid {
				continue
			}
			win.mu.Lock()
			changed := e.w != win.w || e.h != win.h
			win.w, win.h = e.w, e.h
			win.mu.Unlock()
			if changed {
				win.emit(screen.Event{Kind: screen.Resize, W: e.w, H: e.h})
			}
		case evCodeClient:
			if e.msgType == win.atoms["WM_PROTOCOLS"] && e.data0 == win.atoms["WM_DELETE_WINDOW"] {
				win.emit(screen.Event{Kind: screen.Quit})
			}
		}
	}
}
