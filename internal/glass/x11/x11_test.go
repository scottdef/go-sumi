package x11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sumi/internal/glass/screen"
)

func TestParseDisplay(t *testing.T) {
	for _, c := range []struct {
		in, network, addr, number string
		screen                    int
		fail                      bool
	}{
		{":0", "unix", "/tmp/.X11-unix/X0", "0", 0, false},
		{":1.0", "unix", "/tmp/.X11-unix/X1", "1", 0, false},
		{"unix:12.3", "unix", "/tmp/.X11-unix/X12", "12", 3, false},
		{"localhost:10.0", "tcp", "localhost:6010", "10", 0, false},
		{"10.0.0.2:0", "tcp", "10.0.0.2:6000", "0", 0, false},
		{"[::1]:2", "tcp", "[::1]:6002", "2", 0, false},
		{"/private/tmp/com.apple.launchd.x/org.xquartz:0", "unix", "/private/tmp/com.apple.launchd.x/org.xquartz", "0", 0, false},
		{"", "", "", "", 0, true},
		{"host", "", "", "", 0, true},
		{":x", "", "", "", 0, true},
		{":0.-1", "", "", "", 0, true},
		{":99999", "", "", "", 0, true},
	} {
		d, err := parseDisplay(c.in)
		if (err != nil) != c.fail {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if !c.fail && (d.network != c.network || d.addr != c.addr || d.number != c.number || d.screen != c.screen) {
			t.Errorf("%q: %+v", c.in, d)
		}
	}
}

func xauthEntry(family uint16, addr, num, name string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, family)
	for _, s := range [][]byte{[]byte(addr), []byte(num), []byte(name), data} {
		binary.Write(&b, binary.BigEndian, uint16(len(s)))
		b.Write(s)
	}
	return b.Bytes()
}

func TestXauthority(t *testing.T) {
	file := bytes.Join([][]byte{
		xauthEntry(familyLocal, "otherhost", "0", cookieName, []byte("other")),
		xauthEntry(familyLocal, "myhost", "1", cookieName, []byte("display1")),
		xauthEntry(familyLocal, "myhost", "0", "XDM-AUTHORIZATION-1", []byte("xdm")),
		xauthEntry(familyLocal, "myhost", "0", cookieName, []byte("local0")),
		xauthEntry(familyInternet, string([]byte{10, 0, 0, 2}), "0", cookieName, []byte("tcp0")),
		xauthEntry(familyWild, "", "", cookieName, []byte("wild")),
	}, nil)
	entries := parseXauth(append(file, 0, 1, 0)) // a truncated tail is dropped
	if len(entries) != 6 {
		t.Fatalf("%d entries", len(entries))
	}
	local, _ := parseDisplay(":0")
	tcp, _ := parseDisplay("10.0.0.2:0")
	for _, c := range []struct {
		d    display
		host string
		ip   net.IP
		want string
	}{
		{local, "myhost", nil, "local0"},
		{local, "elsewhere", nil, "wild"},
		{tcp, "myhost", net.IPv4(10, 0, 0, 2), "tcp0"},
		{tcp, "myhost", net.IPv4(10, 0, 0, 3), "wild"},
	} {
		if got := string(pickCookie(entries, c.d, c.host, c.ip)); got != c.want {
			t.Errorf("%+v on %s: %q, want %q", c.d, c.host, got, c.want)
		}
	}
	// The file comes from $XAUTHORITY.
	path := filepath.Join(t.TempDir(), "xa")
	os.WriteFile(path, file, 0o600)
	t.Setenv("XAUTHORITY", path)
	got, err := cookie(display{network: "tcp", number: "0"}, &net.TCPAddr{IP: net.IPv4(10, 0, 0, 2)})
	if err != nil || string(got) != "tcp0" {
		t.Errorf("cookie from $XAUTHORITY: %q, %v", got, err)
	}
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	if got, err := cookie(local, nil); got != nil || err != nil {
		t.Errorf("no file: %q, %v", got, err)
	}
}

func openFake(t *testing.T, f *fakeX, title string, w, h int) *Window {
	t.Helper()
	win, err := openOn(f.start(), 0, cookieName, f.cookie, title, w, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { win.Close() })
	return win
}

// sync waits until the server has handled everything sent so far.
func syncX(t *testing.T, win *Window) {
	t.Helper()
	if _, err := win.x.roundTrip(internAtom("SYNC")); err != nil {
		t.Fatal(err)
	}
}

func TestOpen(t *testing.T) {
	f := newFake(t)
	f.cookie = []byte("0123456789abcdef")
	win := openFake(t, f, "glass — é", 320, 200)
	syncX(t, win)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.authName != cookieName || !bytes.Equal(f.authData, f.cookie) {
		t.Errorf("auth %q %q", f.authName, f.authData)
	}
	if f.winW != 320 || f.winH != 200 || !f.mapped || f.gc == 0 || f.wid == 0 || f.wid == f.gc {
		t.Errorf("window %#x %d×%d mapped %v gc %#x", f.wid, f.winW, f.winH, f.mapped, f.gc)
	}
	if f.wid&^0x001fffff != 0x00400000 {
		t.Errorf("window id %#x outside the server's range", f.wid)
	}
	if got := f.props[39]; string(got) != "glass ? \xe9" || f.propType[39] != 31 {
		t.Errorf("WM_NAME %q", got)
	}
	if got := f.props[f.atoms["_NET_WM_NAME"]]; string(got) != "glass — é" || f.propType[f.atoms["_NET_WM_NAME"]] != f.atoms["UTF8_STRING"] {
		t.Errorf("_NET_WM_NAME %q", got)
	}
	if got := f.props[f.atoms["WM_PROTOCOLS"]]; !bytes.Equal(got, u32s(f.atoms["WM_DELETE_WINDOW"])) {
		t.Errorf("WM_PROTOCOLS % x", got)
	}
	if w, h := win.Size(); w != 320 || h != 200 {
		t.Errorf("size %d×%d", w, h)
	}
}

func TestRefused(t *testing.T) {
	f := newFake(t)
	f.cookie = []byte("right")
	_, err := openOn(f.start(), 0, cookieName, []byte("wrong"), "x", 10, 10)
	if err == nil || !strings.Contains(err.Error(), "No protocol specified") {
		t.Errorf("wrong cookie: %v", err)
	}
	f = newFake(t)
	f.failAtom = true
	_, err = openOn(f.start(), 0, "", nil, "x", 10, 10)
	var xe *xerror
	if !errors.As(err, &xe) || xe.code != 11 || xe.major != opInternAtom {
		t.Errorf("an X error on InternAtom: %v", err)
	}
	f = newFake(t)
	f.class = 3 // PseudoColor
	if _, err = openOn(f.start(), 0, "", nil, "x", 10, 10); err == nil {
		t.Error("a pseudo-colour visual opened")
	}
	if _, err = openOn(newFake(t).start(), 3, "", nil, "x", 10, 10); err == nil {
		t.Error("screen 3 of 1 opened")
	}
}

func pattern(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetRGBA(x, y, color.RGBA{uint8(x * 4), uint8(y * 7), uint8(x ^ y), 255})
		}
	}
	return m
}

// TestDraw: strips reach the window pixel for pixel, quantised to the
// visual, in chunks no bigger than the server allows, for each layout.
func TestDraw(t *testing.T) {
	const w, h = 63, 40
	for _, c := range []struct {
		name        string
		depth, bpp  uint8
		pad         uint8
		r, g, b     uint32
		msb         bool
		maxReq      uint16
		wantChunked bool
	}{
		{"24-bit in 32, LSB first", 24, 32, 32, 0xff0000, 0xff00, 0xff, false, 65535, false},
		{"24-bit in 32, MSB first", 24, 32, 32, 0xff0000, 0xff00, 0xff, true, 65535, false},
		{"BGR masks", 24, 32, 32, 0xff, 0xff00, 0xff0000, false, 65535, false},
		{"16-bit 565", 16, 16, 32, 0xf800, 0x7e0, 0x1f, false, 65535, false},
		{"24-bit packed", 24, 24, 32, 0xff0000, 0xff00, 0xff, false, 65535, false},
		{"small requests", 24, 32, 32, 0xff0000, 0xff00, 0xff, false, 1024, true},
	} {
		f := newFake(t)
		f.depth, f.bpp, f.pad, f.r, f.g, f.b, f.msb, f.maxReq = c.depth, c.bpp, c.pad, c.r, c.g, c.b, c.msb, c.maxReq
		win := openFake(t, f, "draw", w, h)
		src := pattern(w, h)
		step, draws := 16, 1
		if c.wantChunked {
			step = h // one strip, more rows than one request holds
		}
		for y := 0; y < h; y += step {
			if err := win.Draw(src.SubImage(image.Rect(0, y, w, min(h, y+step))).(*image.RGBA)); err != nil {
				t.Fatal(err)
			}
			draws++
		}
		// A strip past the window is clipped.
		win.Draw(image.NewRGBA(image.Rect(w-1, h-1, w+50, h+50)))
		win.Flush()
		syncX(t, win)
		f.mu.Lock()
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				s := src.RGBAAt(x, y)
				if x == w-1 && y == h-1 {
					s = color.RGBA{}
				}
				want := color.RGBA{unchannel(channel(s.R, c.r), c.r), unchannel(channel(s.G, c.g), c.g), unchannel(channel(s.B, c.b), c.b), 255}
				if got := f.pix.RGBAAt(x, y); got != want {
					t.Fatalf("%s: pixel (%d,%d) = %v, want %v", c.name, x, y, got, want)
				}
			}
		}
		if chunked := f.puts > draws; chunked != c.wantChunked {
			t.Errorf("%s: %d PutImage requests", c.name, f.puts)
		}
		f.mu.Unlock()
	}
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

func TestEvents(t *testing.T) {
	f := newFake(t)
	win := openFake(t, f, "events", 100, 80)
	if e := next(t, win); e.Kind != screen.Expose || e.W != 100 || e.H != 80 {
		t.Errorf("first event %+v, want the map's Expose", e)
	}
	key := func(code uint8, state uint16) {
		f.event(evCodeKeyPress, func(b []byte) { b[1] = code; le.PutUint32(b[12:], f.wid); le.PutUint16(b[28:], state) })
	}
	key(8, 0)
	key(8, modShift)
	key(8, modControl)
	key(9, modShift)
	key(10, 0)
	key(11, modShift)
	key(12, 0) // Shift_L itself: no event
	key(13, 0)
	key(200, 0) // outside the map
	for _, want := range []screen.Key{{Code: screen.Rune, R: 'a'}, {Code: screen.Rune, R: 'A'}, {Code: screen.Ctrl, R: 'a'},
		{Code: screen.Rune, R: '!'}, {Code: screen.Enter}, {Code: screen.Backtab}, {Code: screen.Rune, R: '€'}} {
		if e := next(t, win); e.Kind != screen.KeyPress || e.Key != want {
			t.Errorf("key %+v, want %+v", e, want)
		}
	}
	button := func(n uint8, x, y int16) {
		f.event(evCodeButtonPress, func(b []byte) {
			b[1] = n
			le.PutUint32(b[12:], f.wid)
			le.PutUint16(b[24:], uint16(x))
			le.PutUint16(b[26:], uint16(y))
		})
	}
	button(1, 10, 20)
	button(5, 0, 0)
	button(4, 0, 0)
	if e := next(t, win); e.Kind != screen.Click || e.X != 10 || e.Y != 20 || e.Button != 1 {
		t.Errorf("click %+v", e)
	}
	if e := next(t, win); e.Kind != screen.Scroll || e.Y != 1 {
		t.Errorf("wheel down %+v", e)
	}
	if e := next(t, win); e.Kind != screen.Scroll || e.Y != -1 {
		t.Errorf("wheel up %+v", e)
	}
	configure := func(w, h uint16) {
		f.event(evCodeConfigure, func(b []byte) {
			le.PutUint32(b[4:], f.wid)
			le.PutUint32(b[8:], f.wid)
			le.PutUint16(b[20:], w)
			le.PutUint16(b[22:], h)
		})
	}
	configure(100, 80) // a move: no resize
	configure(640, 480)
	if e := next(t, win); e.Kind != screen.Resize || e.W != 640 || e.H != 480 {
		t.Errorf("resize %+v", e)
	}
	if w, h := win.Size(); w != 640 || h != 480 {
		t.Errorf("size after resize %d×%d", w, h)
	}
	f.event(evCodeMapping, func(b []byte) {})
	f.event(evCodeClient, func(b []byte) {
		b[1] = 32
		le.PutUint32(b[4:], f.wid)
		le.PutUint32(b[8:], f.atoms["WM_PROTOCOLS"])
		le.PutUint32(b[12:], f.atoms["WM_DELETE_WINDOW"])
	})
	if e := next(t, win); e.Kind != screen.Quit {
		t.Errorf("delete window %+v", e)
	}
	// The server going away closes the events.
	f.c.Close()
	select {
	case _, ok := <-win.Events():
		if ok {
			t.Error("an event after the server closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("events not closed")
	}
	if err := win.Draw(pattern(4, 4)); err == nil {
		if err := win.Flush(); err == nil {
			t.Error("drawing to a closed connection succeeded")
		}
	}
}

// TestCloseUndrained: closing while nobody reads events doesn't hang.
func TestCloseUndrained(t *testing.T) {
	f := newFake(t)
	win := openFake(t, f, "x", 10, 10)
	sent := make(chan struct{})
	go func() {
		// More events than every buffer between here and the app holds;
		// the writes fail once the client closes.
		for i := 0; i < 400; i++ {
			f.event(evCodeExpose, func(b []byte) { le.PutUint32(b[4:], f.wid) })
			if i == 300 {
				close(sent)
			}
		}
	}()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
	}
	done := make(chan struct{})
	go func() { win.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung")
	}
}

func TestKeysymRunes(t *testing.T) {
	for sym, want := range map[uint32]rune{'a': 'a', 0xe9: 'é', 0x01000416: 'Ж', 0xffb7: '7', 0xffab: '+', 0xff80: ' ', 0xffe1: 0, 0xffbe: 0, 0x7f: 0} {
		if got := keysymRune(sym); got != want {
			t.Errorf("keysym %#x: %q, want %q", sym, got, want)
		}
	}
}

func FuzzReply(f *testing.F) {
	fk := newFake(f)
	ok := fk.setupReply(true, "")
	f.Add(ok)
	f.Add(fk.setupReply(false, "no"))
	f.Add(xauthEntry(familyWild, "", "", cookieName, []byte("c")))
	f.Add(make([]byte, 32))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) >= 8 {
			parseSetup(b[8:])
		}
		parseSetup(b)
		parseXauth(b)
		if len(b) >= 32 {
			parseEvent(b[:32])
			parseError(b[:32])
		}
		for per := 0; per < 4; per++ {
			parseKeymap(b, per)
		}
		// The handshake over a stream of these bytes.
		handshake(&rw{r: bytes.NewReader(b)}, "", nil)
	})
}

type rw struct{ r *bytes.Reader }

func (x *rw) Read(p []byte) (int, error)  { return x.r.Read(p) }
func (x *rw) Write(p []byte) (int, error) { return len(p), nil }
