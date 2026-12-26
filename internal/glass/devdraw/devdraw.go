// Package devdraw opens glass in a Plan 9 window: rio's window image
// through /dev/draw, the mouse through /dev/mouse, keys through /dev/cons
// in raw mode.
package devdraw

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"sumi/internal/glass/screen"
)

// file is what the window needs of a device file; ReadAt is pread,
// which /dev/draw's ctl file wants.
type file interface {
	io.ReadWriteCloser
	io.ReaderAt
}

// devices opens device files: the system's, or a test's fakes.
type devices interface {
	open(name string, flag int) (file, error)
}

type osDevices struct{}

func (osDevices) open(name string, flag int) (file, error) { return os.OpenFile(name, flag, 0) }

// border is rio's window border, which a client leaves alone
// (libdraw's Borderwidth).
const border = 4

// bufSize bounds one write to the data file: libdraw's default when the
// file reports no I/O unit.
const bufSize = 8000

// infoSize is the image description that /dev/draw/new and ctl give:
// twelve numbers (one a channel name), each in 12 bytes.
const infoSize = 12 * 12

// Channel descriptors (draw(2)): XRGB32 for loading pixels, GREY1 for
// the opaque mask.
const (
	chanXRGB32 = 0x68081828
	chanGREY1  = 0x31
)

// Image IDs this client allocates.
const (
	idWindow = 1
	idOpaque = 2
	idStrip  = 3
)

var le = binary.LittleEndian

// Window is glass's rio window.
type Window struct {
	dev    devices
	data   file // /dev/draw/N/data
	ctl    file // /dev/draw/N/ctl
	mouse  file
	cons   file
	conctl file
	events chan screen.Event
	quit   chan struct{}
	once   sync.Once

	mu       sync.Mutex
	r        image.Rectangle // the window image's rectangle, border included
	stripR   image.Rectangle // the scratch image's size
	buf      []byte          // messages not yet written
	err      error
	buttons  int
	winID    uint32
	nextName uint32
}

var _ screen.Screen = (*Window)(nil)

// Open attaches to the window the program runs in. The title goes to
// /dev/label; w and h are rio's to choose.
func Open(title string) (*Window, error) { return openOn(osDevices{}, title) }

func openOn(dev devices, title string) (*Window, error) {
	win := &Window{dev: dev, events: make(chan screen.Event, 64), quit: make(chan struct{}), winID: idWindow}
	if err := win.setUp(); err != nil {
		win.closeFiles()
		return nil, err
	}
	win.SetTitle(title)
	go win.readMouse()
	go win.readKeys()
	return win, nil
}

func (win *Window) setUp() error {
	nf, err := win.dev.open("/dev/draw/new", os.O_RDWR)
	if err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	defer nf.Close()
	info := make([]byte, infoSize)
	if _, err := io.ReadFull(nf, info); err != nil {
		return fmt.Errorf("devdraw: /dev/draw/new: %w", err)
	}
	client, err := infoInt(info, 0)
	if err != nil {
		return err
	}
	dir := "/dev/draw/" + strconv.Itoa(client)
	if win.data, err = win.dev.open(dir+"/data", os.O_RDWR); err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	if win.ctl, err = win.dev.open(dir+"/ctl", os.O_RDWR); err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	if win.mouse, err = win.dev.open("/dev/mouse", os.O_RDWR); err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	if win.cons, err = win.dev.open("/dev/cons", os.O_RDONLY); err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	if win.conctl, err = win.dev.open("/dev/consctl", os.O_WRONLY); err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	// Raw mode lasts while consctl is open: keys come one at a time,
	// unechoed.
	if _, err := win.conctl.Write([]byte("rawon")); err != nil {
		return fmt.Errorf("devdraw: rawon: %w", err)
	}
	win.mu.Lock()
	defer win.mu.Unlock()
	// The opaque mask: a 1×1 replicated white GREY1, as libdraw makes.
	win.alloc(idOpaque, chanGREY1, true, image.Rect(0, 0, 1, 1), 0xffffffff)
	return win.attach()
}

// attach names the window image rio gives this window (by /dev/winname,
// which changes at each resize) and reads its rectangle.
func (win *Window) attach() error {
	nf, err := win.dev.open("/dev/winname", os.O_RDONLY)
	if err != nil {
		return fmt.Errorf("devdraw: %w", err)
	}
	b := make([]byte, 256)
	n, err := nf.Read(b)
	nf.Close()
	if err != nil && n == 0 {
		return fmt.Errorf("devdraw: /dev/winname: %w", err)
	}
	name := strings.TrimSpace(string(b[:n]))
	if name == "" || len(name) > 255 {
		return errors.New("devdraw: no window name")
	}
	m := []byte{'n', 0, 0, 0, 0, byte(len(name))}
	le.PutUint32(m[1:], win.winID)
	win.put(append(m, name...))
	if err := win.flushLocked(); err != nil {
		return err
	}
	info := make([]byte, infoSize)
	if n, err := win.ctl.ReadAt(info, 0); n < infoSize {
		return fmt.Errorf("devdraw: ctl: %v", err)
	}
	r, err := infoRect(info, 4)
	if err != nil {
		return err
	}
	if r.Dx() <= 2*border || r.Dy() <= 2*border {
		return fmt.Errorf("devdraw: a window of %v", r)
	}
	win.r = r
	return nil
}

// infoInt is the i'th number of an image description.
func infoInt(info []byte, i int) (int, error) {
	if len(info) < (i+1)*12 {
		return 0, errors.New("devdraw: short image description")
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(info[i*12 : (i+1)*12])))
	if err != nil {
		return 0, fmt.Errorf("devdraw: image description: %w", err)
	}
	return n, nil
}

func infoRect(info []byte, i int) (image.Rectangle, error) {
	var v [4]int
	for k := range v {
		n, err := infoInt(info, i+k)
		if err != nil {
			return image.Rectangle{}, err
		}
		v[k] = n
	}
	return image.Rect(v[0], v[1], v[2], v[3]), nil
}

// put queues one message, writing first if it would not fit.
func (win *Window) put(m []byte) {
	if len(win.buf)+len(m) > bufSize {
		win.flushLocked()
	}
	win.buf = append(win.buf, m...)
}

func (win *Window) flushLocked() error {
	if win.err != nil {
		return win.err
	}
	if len(win.buf) == 0 {
		return nil
	}
	_, err := win.data.Write(win.buf)
	win.buf = win.buf[:0]
	if err != nil {
		win.err = fmt.Errorf("devdraw: %w", err)
	}
	return win.err
}

func putRect(b []byte, r image.Rectangle) {
	le.PutUint32(b, uint32(int32(r.Min.X)))
	le.PutUint32(b[4:], uint32(int32(r.Min.Y)))
	le.PutUint32(b[8:], uint32(int32(r.Max.X)))
	le.PutUint32(b[12:], uint32(int32(r.Max.Y)))
}

// alloc is the 'b' message: allocate image id.
func (win *Window) alloc(id, ch uint32, repl bool, r image.Rectangle, color uint32) {
	m := make([]byte, 51)
	m[0] = 'b'
	le.PutUint32(m[1:], id)
	le.PutUint32(m[5:], 0) // no screen
	m[9] = 0               // no refresh
	le.PutUint32(m[10:], ch)
	clip := r
	if repl {
		m[14] = 1
		clip = image.Rect(-0x3FFFFFFF, -0x3FFFFFFF, 0x3FFFFFFF, 0x3FFFFFFF)
	}
	putRect(m[15:], r)
	putRect(m[31:], clip)
	le.PutUint32(m[47:], color)
	win.put(m)
}

// free is the 'f' message: let go of image id.
func (win *Window) free(id uint32) {
	m := []byte{'f', 0, 0, 0, 0}
	le.PutUint32(m[1:], id)
	win.put(m)
}

// SetTitle writes rio's window label.
func (win *Window) SetTitle(title string) {
	if f, err := win.dev.open("/dev/label", os.O_WRONLY|os.O_TRUNC); err == nil {
		f.Write([]byte(title))
		f.Close()
	}
}

// Size is the window's inside, without rio's border.
func (win *Window) Size() (int, int) {
	win.mu.Lock()
	defer win.mu.Unlock()
	return win.r.Dx() - 2*border, win.r.Dy() - 2*border
}

func (win *Window) Events() <-chan screen.Event { return win.events }

// Draw loads strip into a scratch image the server holds and draws that
// onto the window, which converts it to the screen's depth.
func (win *Window) Draw(strip *image.RGBA) error {
	win.mu.Lock()
	defer win.mu.Unlock()
	w, h := win.r.Dx()-2*border, win.r.Dy()-2*border
	r := strip.Rect.Intersect(image.Rect(0, 0, w, h))
	if r.Empty() {
		return win.err
	}
	sr := image.Rect(0, 0, r.Dx(), r.Dy())
	if !sr.In(win.stripR) {
		if !win.stripR.Empty() {
			win.free(idStrip)
		}
		win.stripR = image.Rect(0, 0, max(sr.Dx(), win.stripR.Dx()), max(sr.Dy(), win.stripR.Dy()))
		win.alloc(idStrip, chanXRGB32, false, win.stripR, 0)
	}
	row := r.Dx() * 4
	rows := max(1, (bufSize-21)/row)
	if 21+row > bufSize {
		// A row too wide for one message goes in pieces across.
		return win.drawWide(strip, r)
	}
	for y := 0; y < r.Dy(); y += rows {
		n := min(rows, r.Dy()-y)
		m := make([]byte, 21, 21+n*row)
		m[0] = 'y'
		le.PutUint32(m[1:], idStrip)
		putRect(m[5:], image.Rect(0, y, r.Dx(), y+n))
		for j := 0; j < n; j++ {
			m = appendXRGB(m, strip.Pix[strip.PixOffset(r.Min.X, r.Min.Y+y+j):strip.PixOffset(r.Max.X, r.Min.Y+y+j)])
		}
		win.put(m)
	}
	win.drawStrip(r, sr)
	return win.err
}

// drawWide loads a strip whose rows don't fit one message, a piece of
// each row at a time.
func (win *Window) drawWide(strip *image.RGBA, r image.Rectangle) error {
	cols := (bufSize - 21) / 4
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x += cols {
			n := min(cols, r.Dx()-x)
			m := make([]byte, 21, 21+n*4)
			m[0] = 'y'
			le.PutUint32(m[1:], idStrip)
			putRect(m[5:], image.Rect(x, y, x+n, y+1))
			off := strip.PixOffset(r.Min.X+x, r.Min.Y+y)
			win.put(appendXRGB(m, strip.Pix[off:off+n*4]))
		}
	}
	win.drawStrip(r, image.Rect(0, 0, r.Dx(), r.Dy()))
	return win.err
}

// drawStrip is the 'd' message: the scratch image's sr onto the window
// at r, inside the border.
func (win *Window) drawStrip(r, sr image.Rectangle) {
	m := make([]byte, 45)
	m[0] = 'd'
	le.PutUint32(m[1:], win.winID)
	le.PutUint32(m[5:], idStrip)
	le.PutUint32(m[9:], idOpaque)
	putRect(m[13:], r.Add(win.r.Min).Add(image.Pt(border, border)))
	// source and mask points: both the origin
	win.put(m)
}

// appendXRGB adds RGBA pixels as XRGB32, which is little-endian: blue
// first.
func appendXRGB(m, src []byte) []byte {
	for i := 0; i+3 < len(src); i += 4 {
		m = append(m, src[i+2], src[i+1], src[i], 0xff)
	}
	return m
}

// Flush writes what is queued and makes it visible ('v').
func (win *Window) Flush() error {
	win.mu.Lock()
	defer win.mu.Unlock()
	win.put([]byte{'v'})
	return win.flushLocked()
}

// emit sends e unless the window is closing.
func (win *Window) emit(e screen.Event) bool {
	select {
	case win.events <- e:
		return true
	case <-win.quit:
		return false
	}
}

// mouseSize is one /dev/mouse record: 'm' or 'r' and four numbers (x, y,
// buttons, msec) of 12 bytes each.
const mouseSize = 1 + 4*12

// readMouse turns mouse records into clicks, wheel scrolls and resizes.
// Its end ends the events.
func (win *Window) readMouse() {
	defer close(win.events)
	b := make([]byte, mouseSize)
	for {
		if _, err := io.ReadFull(win.mouse, b); err != nil {
			return
		}
		if b[0] == 'r' {
			win.mu.Lock()
			old := win.r
			win.free(win.winID)
			win.nextName++
			win.winID = 100 + win.nextName // a new ID for the new image
			err := win.attach()
			r := win.r
			win.mu.Unlock()
			if err != nil {
				win.mu.Lock()
				win.err = err
				win.mu.Unlock()
				return
			}
			if r.Size() != old.Size() {
				if !win.emit(screen.Event{Kind: screen.Resize, W: r.Dx() - 2*border, H: r.Dy() - 2*border}) {
					return
				}
			} else if !win.emit(screen.Event{Kind: screen.Expose, W: r.Dx() - 2*border, H: r.Dy() - 2*border}) {
				return // moved: rio may not have kept the pixels
			}
			continue
		}
		if b[0] != 'm' {
			continue
		}
		v, ok := mouseNumbers(b[1:])
		if !ok {
			continue
		}
		win.mu.Lock()
		x, y := v[0]-win.r.Min.X-border, v[1]-win.r.Min.Y-border
		pressed := v[2] &^ win.buttons
		win.buttons = v[2]
		win.mu.Unlock()
		for bit, n := range []int{1, 2, 3} {
			if pressed&(1<<bit) != 0 && !win.emit(screen.Event{Kind: screen.Click, X: x, Y: y, Button: n}) {
				return
			}
		}
		if pressed&8 != 0 && !win.emit(screen.Event{Kind: screen.Scroll, X: x, Y: -1}) {
			return
		}
		if pressed&16 != 0 && !win.emit(screen.Event{Kind: screen.Scroll, X: x, Y: 1}) {
			return
		}
	}
}

func mouseNumbers(b []byte) ([3]int, bool) {
	var v [3]int
	for i := range v {
		n, err := strconv.Atoi(strings.TrimSpace(string(b[i*12 : (i+1)*12])))
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// Plan 9's private-use runes for keys (keyboard.h).
const (
	kf     = 0xF000
	kHome  = kf | 0x0D
	kUp    = kf | 0x0E
	kPgUp  = kf | 0x0F
	kLeft  = kf | 0x11
	kRight = kf | 0x12
	kPgDn  = kf | 0x13
	kEnd   = kf | 0x18
	kDown  = 0xF800 // Kview
)

// keyOf is the key a rune from /dev/cons makes.
func keyOf(r rune) (screen.Key, bool) {
	switch r {
	case kHome:
		return screen.Key{Code: screen.Home}, true
	case kUp:
		return screen.Key{Code: screen.Up}, true
	case kDown:
		return screen.Key{Code: screen.Down}, true
	case kLeft:
		return screen.Key{Code: screen.Left}, true
	case kRight:
		return screen.Key{Code: screen.Right}, true
	case kPgUp:
		return screen.Key{Code: screen.PgUp}, true
	case kPgDn:
		return screen.Key{Code: screen.PgDn}, true
	case kEnd:
		return screen.Key{Code: screen.End}, true
	case '\n', '\r':
		return screen.Key{Code: screen.Enter}, true
	case '\t':
		return screen.Key{Code: screen.Tab}, true
	case 0x08:
		return screen.Key{Code: screen.Backspace}, true
	case 0x7f: // Del, Plan 9's interrupt key
		return screen.Key{Code: screen.Delete}, true
	case 0x1b:
		return screen.Key{Code: screen.Esc}, true
	}
	switch {
	case r >= 1 && r <= 26:
		return screen.Key{Code: screen.Ctrl, R: 'a' + r - 1}, true
	case r < 0x20, r >= kf && r <= 0xF8FF, r == utf8.RuneError:
		return screen.Key{}, false
	}
	return screen.Key{Code: screen.Rune, R: r}, true
}

// readKeys decodes runes from /dev/cons.
func (win *Window) readKeys() {
	b := make([]byte, 64)
	n := 0
	for {
		m, err := win.cons.Read(b[n:])
		n += m
		i := 0
		for i < n && (utf8.FullRune(b[i:n]) || n-i >= utf8.UTFMax) {
			r, size := utf8.DecodeRune(b[i:n])
			i += size
			if k, ok := keyOf(r); ok && !win.emit(screen.Event{Kind: screen.KeyPress, Key: k}) {
				return
			}
		}
		n = copy(b, b[i:n])
		if err != nil {
			return
		}
	}
}

// Close frees the client's images and closes the devices, which leaves
// raw mode.
func (win *Window) Close() error {
	win.once.Do(func() {
		close(win.quit)
		win.mu.Lock()
		if win.data != nil && win.err == nil && !win.r.Empty() {
			if !win.stripR.Empty() {
				win.free(idStrip)
			}
			win.free(idOpaque)
			win.free(win.winID)
			win.flushLocked()
		}
		win.mu.Unlock()
		win.closeFiles()
	})
	return nil
}

func (win *Window) closeFiles() {
	for _, f := range []file{win.data, win.ctl, win.mouse, win.cons, win.conctl} {
		if f != nil {
			f.Close()
		}
	}
}
