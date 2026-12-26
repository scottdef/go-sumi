package devdraw

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"sumi/internal/glass/screen"
)

// fakeDev is rio and devdraw for one client: a 1024×768 XRGB32 screen,
// a window on it by name, and pipes for the mouse and keys.
type fakeDev struct {
	t       *testing.T
	mu      sync.Mutex
	screen  []byte // XRGB32, 1024 wide
	windows map[string]image.Rectangle
	winname string
	images  map[uint32]*fimage
	infoID  uint32
	writes  int
	label   string
	consctl string
	flushes int
	failNew bool

	mouseR, consR *io.PipeReader
	mouseW, consW *io.PipeWriter
}

type fimage struct {
	r      image.Rectangle
	ch     uint32
	pix    []byte // XRGB32 rows, for scratch images
	window bool   // on the screen
}

const scrW, scrH = 1024, 768

func newDev(t *testing.T) *fakeDev {
	d := &fakeDev{t: t, screen: make([]byte, scrW*scrH*4), images: map[uint32]*fimage{},
		windows: map[string]image.Rectangle{"window.1.1": image.Rect(100, 50, 500, 350)}, winname: "window.1.1"}
	d.mouseR, d.mouseW = io.Pipe()
	d.consR, d.consW = io.Pipe()
	t.Cleanup(func() { d.mouseW.Close(); d.consW.Close() })
	return d
}

func info(n ...any) []byte {
	var b bytes.Buffer
	for _, v := range n {
		fmt.Fprintf(&b, "%11v ", v)
	}
	return b.Bytes()
}

func (d *fakeDev) open(name string, flag int) (file, error) {
	switch name {
	case "/dev/draw/new":
		if d.failNew {
			return nil, os.ErrNotExist
		}
		return &rfile{r: bytes.NewReader(info(7, 0, "x8r8g8b8", 0, 0, 0, scrW, scrH, 0, 0, scrW, scrH))}, nil
	case "/dev/draw/7/data":
		return &wfile{w: d.data}, nil
	case "/dev/draw/7/ctl":
		return &ctlFile{d: d}, nil
	case "/dev/mouse":
		return &rfile{r: d.mouseR}, nil
	case "/dev/cons":
		return &rfile{r: d.consR}, nil
	case "/dev/consctl":
		return &wfile{w: func(b []byte) error { d.mu.Lock(); d.consctl += string(b); d.mu.Unlock(); return nil }}, nil
	case "/dev/winname":
		d.mu.Lock()
		defer d.mu.Unlock()
		return &rfile{r: strings.NewReader(d.winname)}, nil
	case "/dev/label":
		return &wfile{w: func(b []byte) error { d.mu.Lock(); d.label = string(b); d.mu.Unlock(); return nil }}, nil
	}
	return nil, fmt.Errorf("fake: %s: %w", name, os.ErrNotExist)
}

type rfile struct{ r io.Reader }

func (f *rfile) Read(p []byte) (int, error)            { return f.r.Read(p) }
func (f *rfile) Write(p []byte) (int, error)           { return 0, errors.New("read only") }
func (f *rfile) ReadAt(p []byte, _ int64) (int, error) { return 0, errors.New("no pread") }
func (f *rfile) Close() error {
	if c, ok := f.r.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

type wfile struct{ w func([]byte) error }

func (f *wfile) Read(p []byte) (int, error) { return 0, io.EOF }
func (f *wfile) Write(p []byte) (int, error) {
	if err := f.w(p); err != nil {
		return 0, err
	}
	return len(p), nil
}
func (f *wfile) ReadAt(p []byte, _ int64) (int, error) { return 0, errors.New("no pread") }
func (f *wfile) Close() error                          { return nil }

type ctlFile struct {
	wfile
	d *fakeDev
}

func (f *ctlFile) ReadAt(p []byte, off int64) (int, error) {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	im := f.d.images[f.d.infoID]
	if im == nil {
		return 0, errors.New("no image")
	}
	r := im.r
	return copy(p, info(f.d.infoID, 0, "x8r8g8b8", 0, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)), nil
}

func rect(b []byte) image.Rectangle {
	return image.Rect(int(int32(le.Uint32(b))), int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:]))), int(int32(le.Uint32(b[12:]))))
}

// data interprets one write of draw messages, as devdraw does: all of it
// or an error.
func (d *fakeDev) data(b []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(b) > bufSize {
		return fmt.Errorf("a %d-byte write", len(b))
	}
	d.writes++
	for len(b) > 0 {
		need := map[byte]int{'b': 51, 'd': 45, 'f': 5, 'v': 1, 'y': 21, 'n': 6}[b[0]]
		if need == 0 || len(b) < need {
			return fmt.Errorf("bad message %q", b[0])
		}
		id := uint32(0)
		if need > 1 {
			id = le.Uint32(b[1:])
		}
		switch b[0] {
		case 'b':
			if d.images[id] != nil {
				return fmt.Errorf("image %d exists", id)
			}
			r := rect(b[15:])
			im := &fimage{r: r, ch: le.Uint32(b[10:])}
			if im.ch == chanXRGB32 {
				im.pix = make([]byte, r.Dx()*r.Dy()*4)
			} else if im.ch != chanGREY1 || b[14] != 1 {
				return fmt.Errorf("unexpected image %#x", im.ch)
			}
			d.images[id] = im
			d.infoID = id
		case 'n':
			n := int(b[5])
			name := string(b[6 : 6+n])
			wr, ok := d.windows[name]
			if !ok {
				return fmt.Errorf("no window %q", name)
			}
			if d.images[id] != nil {
				return fmt.Errorf("image %d exists", id)
			}
			d.images[id] = &fimage{r: wr, window: true}
			d.infoID = id
			need += n
		case 'f':
			if d.images[id] == nil {
				return fmt.Errorf("free of unknown image %d", id)
			}
			delete(d.images, id)
		case 'v':
			d.flushes++
		case 'y':
			im := d.images[id]
			r := rect(b[5:])
			n := r.Dx() * r.Dy() * 4
			if im == nil || im.pix == nil || !r.In(im.r) || len(b) < 21+n {
				return fmt.Errorf("bad load %v into %d", r, id)
			}
			for y := r.Min.Y; y < r.Max.Y; y++ {
				copy(im.pix[(y*im.r.Dx()+r.Min.X)*4:], b[21+(y-r.Min.Y)*r.Dx()*4:][:r.Dx()*4])
			}
			need += n
		case 'd':
			dst, src, mask := d.images[id], d.images[le.Uint32(b[5:])], d.images[le.Uint32(b[9:])]
			r := rect(b[13:])
			if dst == nil || !dst.window || src == nil || src.pix == nil || mask == nil || mask.ch != chanGREY1 {
				return errors.New("bad draw")
			}
			// Clipped to the window, as devdraw clips.
			for y := max(r.Min.Y, dst.r.Min.Y); y < min(r.Max.Y, dst.r.Max.Y); y++ {
				for x := max(r.Min.X, dst.r.Min.X); x < min(r.Max.X, dst.r.Max.X); x++ {
					sx, sy := x-r.Min.X, y-r.Min.Y
					if sx < src.r.Dx() && sy < src.r.Dy() {
						copy(d.screen[(y*scrW+x)*4:][:4], src.pix[(sy*src.r.Dx()+sx)*4:])
					}
				}
			}
		}
		b = b[need:]
	}
	return nil
}

func (d *fakeDev) at(x, y int) [4]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	var p [4]byte
	copy(p[:], d.screen[(y*scrW+x)*4:])
	return p
}

func (d *fakeDev) mouse(kind byte, x, y, buttons int) {
	fmt.Fprintf(d.mouseW, "%c%11d %11d %11d %11d ", kind, x, y, buttons, 0)
}

func open(t *testing.T) (*fakeDev, *Window) {
	d := newDev(t)
	win, err := openOn(d, "sumi glass — PLAN.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { win.Close() })
	return d, win
}

func next(t *testing.T, win *Window) screen.Event {
	t.Helper()
	select {
	case e, ok := <-win.Events():
		if !ok {
			t.Fatal("events closed")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return screen.Event{}
}

func pattern(r image.Rectangle) *image.RGBA {
	m := image.NewRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			m.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
		}
	}
	return m
}

func TestOpen(t *testing.T) {
	d, win := open(t)
	if w, h := win.Size(); w != 392 || h != 292 {
		t.Errorf("size %dx%d, want the window less rio's border", w, h)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.consctl != "rawon" || d.label != "sumi glass — PLAN.md" {
		t.Errorf("consctl %q, label %q", d.consctl, d.label)
	}
}

func TestOpenFails(t *testing.T) {
	d := newDev(t)
	d.failNew = true
	if _, err := openOn(d, "x"); err == nil {
		t.Error("opened without /dev/draw")
	}
	d = newDev(t)
	d.winname = "window.9.9"
	if _, err := openOn(d, "x"); err == nil {
		t.Error("attached to a window that isn't there")
	}
}

// TestDraw: every pixel lands in the window, inside its border, with
// each write a whole number of messages within the buffer size.
func TestDraw(t *testing.T) {
	d, win := open(t)
	w, h := win.Size()
	for y := 0; y < h; y += 32 {
		if err := win.Draw(pattern(image.Rect(0, y, w, min(y+32, h)))); err != nil {
			t.Fatal(err)
		}
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := d.at(100+border+x, 50+border+y)
			if p[2] != uint8(x) || p[1] != uint8(y) || p[0] != uint8(x^y) {
				t.Fatalf("pixel %d,%d is %v", x, y, p)
			}
		}
	}
	if p := d.at(100, 50); p != [4]byte{} {
		t.Errorf("the border was drawn on: %v", p)
	}
	d.mu.Lock()
	t.Logf("%d writes for a %d×%d frame", d.writes, w, h)
	if d.flushes != 1 {
		t.Errorf("%d flushes", d.flushes)
	}
	d.mu.Unlock()
	// A taller strip grows the scratch image; one off the window is
	// clipped.
	if err := win.Draw(pattern(image.Rect(0, 0, 50, 100))); err != nil {
		t.Fatal(err)
	}
	if err := win.Draw(pattern(image.Rect(w-5, h-5, w+50, h+50))); err != nil {
		t.Fatal(err)
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
}

// TestDrawWide: a row longer than one message goes in pieces.
func TestDrawWide(t *testing.T) {
	d := newDev(t)
	d.windows["window.1.1"] = image.Rect(0, 0, scrW, 40)
	win, err := openOn(d, "x")
	if err != nil {
		t.Fatal(err)
	}
	defer win.Close()
	w, h := win.Size()
	if err := win.Draw(pattern(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, x := range []int{0, w / 2, w - 1} {
		if p := d.at(border+x, border+h-1); p[2] != uint8(x) || p[1] != uint8(h-1) {
			t.Errorf("pixel %d: %v", x, p)
		}
	}
	// A window wider than 8000 bytes a row (the fake's screen clips the
	// draw; the scratch image shows the load).
	m := image.NewRGBA(image.Rect(0, 0, 2100, 2))
	m.SetRGBA(2050, 1, color.RGBA{9, 8, 7, 255})
	win.mu.Lock()
	win.r = image.Rect(0, 0, 2200, 50)
	win.mu.Unlock()
	if err := win.Draw(m); err != nil {
		t.Fatal(err)
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	px := d.images[idStrip].pix[(1*d.images[idStrip].r.Dx()+2050)*4:][:4]
	d.mu.Unlock()
	if !bytes.Equal(px, []byte{7, 8, 9, 0xff}) {
		t.Errorf("wide row pixel %v", px)
	}
}

func TestMouse(t *testing.T) {
	d, win := open(t)
	d.mouse('m', 104+10, 54+20, 1)
	if e := next(t, win); e.Kind != screen.Click || e.X != 10 || e.Y != 20 || e.Button != 1 {
		t.Errorf("click %+v", e)
	}
	d.mouse('m', 104+11, 54+20, 1) // held: no new click
	d.mouse('m', 104+11, 54+20, 0)
	d.mouse('m', 104+30, 54+40, 4)
	if e := next(t, win); e.Kind != screen.Click || e.X != 30 || e.Y != 40 || e.Button != 3 {
		t.Errorf("right click %+v", e)
	}
	d.mouse('m', 104+30, 54+40, 16)
	d.mouse('m', 104+30, 54+40, 0)
	d.mouse('m', 104+30, 54+40, 8)
	for _, want := range []int{1, -1} {
		if e := next(t, win); e.Kind != screen.Scroll || e.Y != want {
			t.Errorf("scroll %+v, want %d", e, want)
		}
	}
	fmt.Fprint(d.mouseW, "m"+strings.Repeat("x", 48)) // garbage: skipped
	d.mouse('m', 104, 54, 2)
	if e := next(t, win); e.Button != 2 {
		t.Errorf("after garbage: %+v", e)
	}
}

// TestResize: rio's resize record reattaches under the new window name.
func TestResize(t *testing.T) {
	d, win := open(t)
	d.mu.Lock()
	d.windows["window.1.2"] = image.Rect(10, 10, 610, 410)
	d.winname = "window.1.2"
	d.mu.Unlock()
	d.mouse('r', 0, 0, 0)
	if e := next(t, win); e.Kind != screen.Resize || e.W != 592 || e.H != 392 {
		t.Fatalf("event %+v", e)
	}
	win.Draw(pattern(image.Rect(0, 0, 592, 392)))
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	if p := d.at(10+border+591, 10+border+391); p[2] != 591&0xff {
		t.Errorf("pixel %v", p)
	}
	d.mu.Lock()
	_, old := d.images[idWindow]
	d.mu.Unlock()
	if old {
		t.Error("the old window image wasn't freed")
	}
	// Moved, not resized: an Expose of everything.
	d.mu.Lock()
	d.windows["window.1.3"] = image.Rect(20, 20, 620, 420)
	d.winname = "window.1.3"
	d.mu.Unlock()
	d.mouse('r', 0, 0, 0)
	if e := next(t, win); e.Kind != screen.Expose || e.W != 592 {
		t.Errorf("event %+v", e)
	}
}

func TestKeys(t *testing.T) {
	d, win := open(t)
	in := "jé\x04\t\n\x08\x7f\x1b" + string(rune(kUp)) + string(rune(kDown)) + string(rune(kPgDn)) + string(rune(kHome)) + string(rune(0xF015)) + "q"
	go func() {
		// A byte at a time: runes split across reads still decode.
		for _, c := range []byte(in) {
			d.consW.Write([]byte{c})
		}
	}()
	for _, want := range []screen.Key{{Code: screen.Rune, R: 'j'}, {Code: screen.Rune, R: 'é'}, {Code: screen.Ctrl, R: 'd'},
		{Code: screen.Tab}, {Code: screen.Enter}, {Code: screen.Backspace}, {Code: screen.Delete}, {Code: screen.Esc},
		{Code: screen.Up}, {Code: screen.Down}, {Code: screen.PgDn}, {Code: screen.Home}, {Code: screen.Rune, R: 'q'}} {
		if e := next(t, win); e.Kind != screen.KeyPress || e.Key != want {
			t.Errorf("%+v, want %+v", e.Key, want)
		}
	}
}

// TestCloseFrees: Close lets go of every image and ends the events.
func TestCloseFrees(t *testing.T) {
	d, win := open(t)
	win.Draw(pattern(image.Rect(0, 0, 10, 10)))
	win.Flush()
	win.Close()
	d.mu.Lock()
	n := len(d.images)
	d.mu.Unlock()
	if n != 0 {
		t.Errorf("%d images left", n)
	}
	d.mouseW.Close()
	for range win.Events() {
	}
}

func TestInfo(t *testing.T) {
	b := info(7, 0, "x8r8g8b8", 0, -5, 6, 70, 80, 0, 0, 1, 1)
	if n, err := infoInt(b, 0); n != 7 || err != nil {
		t.Errorf("%d %v", n, err)
	}
	if r, err := infoRect(b, 4); r != image.Rect(-5, 6, 70, 80) || err != nil {
		t.Errorf("%v %v", r, err)
	}
	if _, err := infoInt(b, 2); err == nil {
		t.Error("a channel name read as a number")
	}
	if _, err := infoInt(b[:20], 3); err == nil {
		t.Error("short info read")
	}
}

func FuzzMouse(f *testing.F) {
	f.Add([]byte("m        104          54           1           0 "))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) >= 36 {
			mouseNumbers(b)
		}
		infoRect(b, 0)
		for _, r := range string(b) {
			keyOf(r)
		}
	})
}
