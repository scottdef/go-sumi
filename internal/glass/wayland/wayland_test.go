//go:build linux || freebsd || openbsd || netbsd || dragonfly

package wayland

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"sumi/internal/glass/screen"
)

const testKeymap = `xkb_keymap {
xkb_keycodes "test" {
	minimum = 8;
	maximum = 255;
	<ESC>                = 9;
	<AE02>               = 11;
	<TAB>                = 23;
	<AD01>               = 24;
	<AC01>               = 38;
	<AC07>               = 44;
	<LFSH>               = 50;
	<UP>                 = 111;
	alias <LatQ> = <AD01>;
	indicator 1 = "Caps Lock";
};
xkb_types "complete" {
	virtual_modifiers NumLock;
	type "ALPHABETIC" {
		modifiers= Shift+Lock;
		map[Shift]= Level2;
		level_name[Level1]= "Lower Case";
	};
};
xkb_symbols "pc+fr" {
	name[group1]="French";
	key <ESC>                {	[          Escape ] };
	key <AE02>               {	[          eacute,               2 ] };
	key <TAB>                {	[             Tab,    ISO_Left_Tab ] };
	key <AD01>               {	type= "ALPHABETIC", symbols[Group1]= [ a, A ] };
	key <AC01>               {	[               q,               Q ] };
	key <AC07>               {
		type= "ALPHABETIC",
		symbols[Group1]= [               j,               J ],
		symbols[Group2]= [   Cyrillic_o,   Cyrillic_O ]
	};
	key <UP>                 {	[              Up ] };
	key <LFSH>               {	[         Shift_L ] };
	modifier_map Shift { <LFSH> };
};
};
`

func open(t *testing.T, setup func(f *fake)) (*fake, *Window) {
	t.Helper()
	f, c := newFake(t)
	if setup != nil {
		setup(f)
	}
	f.start()
	win, err := openOn(c, "sumi glass — PLAN.md", 320, 200)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { win.Close() })
	return f, win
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

func TestOpen(t *testing.T) {
	f, win := open(t, nil)
	f.waitFor("ack")
	if w, h := win.Size(); w != 320 || h != 200 {
		t.Errorf("size %dx%d", w, h)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.title != "sumi glass — PLAN.md" || f.appID != "sumi" {
		t.Errorf("title %q, app id %q", f.title, f.appID)
	}
	if len(f.acked) != 1 || f.acked[0] != 101 {
		t.Errorf("acked %v", f.acked)
	}
	if f.decoMode != decoServerSide {
		t.Errorf("decoration mode %d", f.decoMode)
	}
}

// TestBindVersions: glass binds no newer version than it speaks.
func TestBindVersions(t *testing.T) {
	f, c := newFake(t)
	f.start()
	go func() {
		win, err := openOn(c, "x", 10, 10)
		if err == nil {
			defer win.Close()
		}
	}()
	want := map[string]bool{"bind wl_compositor v4": true, "bind wl_shm v1": true, "bind xdg_wm_base v1": true, "bind wl_seat v5": true}
	for len(want) > 0 {
		select {
		case r := <-f.requests:
			if strings.HasPrefix(r, "bind wl_output") {
				t.Error("bound wl_output, which glass doesn't use")
			}
			delete(want, r)
		case <-time.After(5 * time.Second):
			t.Fatalf("missing %v", want)
		}
	}
}

func TestMissingGlobal(t *testing.T) {
	f, c := newFake(t)
	f.globals = defaultGlobals[:2] // no xdg_wm_base
	f.start()
	_, err := openOn(c, "x", 10, 10)
	if err == nil || !strings.Contains(err.Error(), "xdg_wm_base") {
		t.Fatalf("err %v", err)
	}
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

// TestDraw: every pixel reaches the shared buffer as XRGB8888, with the
// damage drawn.
func TestDraw(t *testing.T) {
	f, win := open(t, nil)
	if err := win.Draw(pattern(image.Rect(0, 0, 320, 100))); err != nil {
		t.Fatal(err)
	}
	if err := win.Draw(pattern(image.Rect(0, 100, 320, 200))); err != nil {
		t.Fatal(err)
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	fr := <-f.commits
	if fr.w != 320 || fr.h != 200 || fr.damage != [4]int32{0, 0, 320, 200} {
		t.Fatalf("frame %dx%d, damage %v", fr.w, fr.h, fr.damage)
	}
	f.mu.Lock()
	for _, b := range f.buffers {
		if b.format != formatXRGB8888 || b.stride != 320*4 {
			t.Errorf("buffer %+v", b)
		}
	}
	f.mu.Unlock()
	for y := 0; y < 200; y++ {
		for x := 0; x < 320; x++ {
			p := fr.pix[(y*320+x)*4:]
			if p[2] != uint8(x) || p[1] != uint8(y) || p[0] != uint8(x^y) {
				t.Fatalf("pixel %d,%d is %v", x, y, p[:4])
			}
		}
	}
	// A second frame: only what changed is damaged, and it waits for the
	// release of the first (which the fake sends at once).
	if err := win.Draw(pattern(image.Rect(10, 20, 30, 40))); err != nil {
		t.Fatal(err)
	}
	win.Flush()
	if fr := <-f.commits; fr.damage != [4]int32{10, 20, 20, 20} {
		t.Errorf("damage %v", fr.damage)
	}
	// Nothing drawn, nothing committed.
	win.Flush()
	select {
	case <-f.commits:
		t.Error("an empty flush committed")
	case <-time.After(50 * time.Millisecond):
	}
	// Strips off the window are clipped, not an error.
	if err := win.Draw(pattern(image.Rect(300, 190, 400, 300))); err != nil {
		t.Error(err)
	}
}

func TestResize(t *testing.T) {
	f, win := open(t, nil)
	win.Draw(pattern(image.Rect(0, 0, 320, 200)))
	win.Flush()
	<-f.commits
	f.configure(500, 300)
	if e := next(t, win); e.Kind != screen.Resize || e.W != 500 || e.H != 300 {
		t.Fatalf("event %+v", e)
	}
	if w, h := win.Size(); w != 500 || h != 300 {
		t.Errorf("size %dx%d", w, h)
	}
	win.Draw(pattern(image.Rect(0, 0, 500, 300)))
	win.Flush()
	if fr := <-f.commits; fr.w != 500 || fr.h != 300 {
		t.Errorf("frame %dx%d", fr.w, fr.h)
	}
	f.waitFor("buffer destroy")
	// The compositor's choice (0×0) or the same size: no Resize.
	f.configure(0, 0)
	f.configure(500, 300)
	f.event(f.id("xdg_toplevel"), 1, nil)
	if e := next(t, win); e.Kind != screen.Quit {
		t.Errorf("event %+v, want Quit only", e)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		f.mu.Lock()
		n := len(f.acked)
		f.mu.Unlock()
		if n == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d configures acked, want 4", n)
		}
	}
}

func TestPing(t *testing.T) {
	f, _ := open(t, nil)
	f.event(f.id("xdg_wm_base"), 0, func(m *msg) { m.u32(77) })
	f.waitFor("pong")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pongs) != 1 || f.pongs[0] != 77 {
		t.Errorf("pongs %v", f.pongs)
	}
}

func key(f *fake, code, state uint32) {
	f.event(f.id("wl_keyboard"), 3, func(m *msg) { m.u32(1).u32(0).u32(code - 8).u32(state) })
}

func mods(f *fake, dep, lock uint32) {
	f.event(f.id("wl_keyboard"), 4, func(m *msg) { m.u32(1).u32(dep).u32(0).u32(lock).u32(0) })
}

// TestKeys: keys go through the compositor's keymap (here French, where
// the key at QWERTY's q types a), with Shift, Caps Lock and Ctrl.
func TestKeys(t *testing.T) {
	f, win := open(t, func(f *fake) { f.keymap = testKeymap })
	f.waitFor("keyboard")
	for _, c := range []struct {
		code, dep, lock uint32
		want            screen.Key
	}{
		{24, 0, 0, screen.Key{Code: screen.Rune, R: 'a'}},
		{24, modShift, 0, screen.Key{Code: screen.Rune, R: 'A'}},
		{24, 0, modLock, screen.Key{Code: screen.Rune, R: 'A'}},
		{24, modShift, modLock, screen.Key{Code: screen.Rune, R: 'a'}},
		{11, 0, modLock, screen.Key{Code: screen.Rune, R: 'é'}}, // Lock is for letters only
		{11, modShift, 0, screen.Key{Code: screen.Rune, R: '2'}},
		{38, modCtrl, 0, screen.Key{Code: screen.Ctrl, R: 'q'}},
		{44, 0, 0, screen.Key{Code: screen.Rune, R: 'j'}},
		{23, modShift, 0, screen.Key{Code: screen.Backtab}},
		{9, 0, 0, screen.Key{Code: screen.Esc}},
		{111, 0, 0, screen.Key{Code: screen.Up}},
	} {
		mods(f, c.dep, c.lock)
		key(f, c.code, 1)
		key(f, c.code, 0)
		if e := next(t, win); e.Kind != screen.KeyPress || e.Key != c.want {
			t.Errorf("code %d mods %d/%d: %+v, want %+v", c.code, c.dep, c.lock, e, c.want)
		}
	}
	// Shift alone, and a code the keymap lacks, make nothing.
	mods(f, 0, 0)
	key(f, 50, 1)
	key(f, 200, 1)
	key(f, 44, 1)
	if e := next(t, win); e.Key.R != 'j' {
		t.Errorf("after ignored keys: %+v", e)
	}
}

// TestUSFallback: with no keymap from the compositor, keys are US QWERTY.
func TestUSFallback(t *testing.T) {
	f, win := open(t, nil)
	f.waitFor("keyboard")
	for code, want := range map[uint32]screen.Key{24: {Code: screen.Rune, R: 'q'}, 44 + 8: {Code: screen.Rune, R: 'z'},
		109 + 8: {Code: screen.PgDn}, 28 + 8: {Code: screen.Enter}, 57 + 8: {Code: screen.Rune, R: ' '}} {
		key(f, code, 1)
		if e := next(t, win); e.Key != want {
			t.Errorf("code %d: %+v, want %+v", code, e.Key, want)
		}
	}
}

// TestRepeat: a held key repeats at the compositor's rate after its
// delay, and stops at release.
func TestRepeat(t *testing.T) {
	f, win := open(t, nil)
	f.waitFor("keyboard")
	f.event(f.id("wl_keyboard"), 5, func(m *msg) { m.i32(100).i32(20) }) // 100/s after 20 ms
	mods(f, 0, 0)                                                        // a round trip's worth of order
	key(f, 108+8, 1)                                                     // Down
	start := time.Now()
	for i := 0; i < 4; i++ {
		if e := next(t, win); e.Key.Code != screen.Down {
			t.Fatalf("event %+v", e)
		}
	}
	if d := time.Since(start); d < 40*time.Millisecond {
		t.Errorf("4 presses in %v: repeating too fast", d)
	}
	key(f, 108+8, 0)
	time.Sleep(30 * time.Millisecond)
	for len(win.Events()) > 0 {
		<-win.Events()
	}
	select {
	case e := <-win.Events():
		t.Errorf("a repeat after release: %+v", e)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestPointer(t *testing.T) {
	f, win := open(t, nil)
	f.waitFor("keyboard")
	p := f.id("wl_pointer")
	fx := func(v float64) uint32 { return uint32(int32(v * 256)) }
	f.event(p, 0, func(m *msg) { m.u32(1).u32(f.id("wl_surface")).u32(fx(10.5)).u32(fx(20.75)) })
	f.event(p, 3, func(m *msg) { m.u32(2).u32(0).u32(0x110).u32(1) })
	if e := next(t, win); e.Kind != screen.Click || e.X != 10 || e.Y != 20 || e.Button != 1 {
		t.Errorf("click %+v", e)
	}
	f.event(p, 3, func(m *msg) { m.u32(2).u32(0).u32(0x110).u32(0) }) // release: nothing
	f.event(p, 2, func(m *msg) { m.u32(0).u32(fx(100)).u32(fx(50)) })
	f.event(p, 3, func(m *msg) { m.u32(3).u32(0).u32(0x111).u32(1) })
	if e := next(t, win); e.Kind != screen.Click || e.X != 100 || e.Y != 50 || e.Button != 3 {
		t.Errorf("right click %+v", e)
	}
	// A wheel notch with axis_discrete, then its axis event: one scroll.
	f.event(p, 8, func(m *msg) { m.u32(0).i32(1) })
	f.event(p, 4, func(m *msg) { m.u32(0).u32(0).u32(fx(10)) })
	// Touchpad motion without notches: one scroll per 10 units, up.
	f.event(p, 4, func(m *msg) { m.u32(0).u32(0).u32(fx(-6)) })
	f.event(p, 4, func(m *msg) { m.u32(0).u32(0).u32(fx(-6)) })
	f.event(p, 4, func(m *msg) { m.u32(0).u32(1).u32(fx(50)) }) // horizontal: ignored
	f.event(p, 3, func(m *msg) { m.u32(3).u32(0).u32(0x112).u32(1) })
	for _, want := range []screen.Event{{Kind: screen.Scroll, X: 100, Y: 1}, {Kind: screen.Scroll, X: 100, Y: -1}, {Kind: screen.Click, X: 100, Y: 50, Button: 2}} {
		if e := next(t, win); e != want {
			t.Errorf("%+v, want %+v", e, want)
		}
	}
}

// TestProtocolError: the compositor's error ends the window, and says
// why.
func TestProtocolError(t *testing.T) {
	f, win := open(t, nil)
	f.event(1, evDisplayError, func(m *msg) { m.u32(5).u32(2).str("invalid size") })
	for range win.Events() {
	}
	if err := win.Flush(); err == nil || !strings.Contains(err.Error(), "invalid size") {
		t.Errorf("flush after the error: %v", err)
	}
	if err := win.Draw(pattern(image.Rect(0, 0, 4, 4))); err == nil {
		t.Error("draw after the error worked")
	}
}

func TestServerGone(t *testing.T) {
	f, win := open(t, nil)
	f.c.Close()
	select {
	case _, ok := <-win.Events():
		if ok {
			t.Error("an event after the compositor left")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("events not closed")
	}
}

// TestCloseUndrained: closing while nobody reads events doesn't hang.
func TestCloseUndrained(t *testing.T) {
	f, win := open(t, nil)
	f.waitFor("keyboard")
	go func() {
		for i := 0; i < 300; i++ {
			key(f, 44, 1)
		}
	}()
	time.Sleep(50 * time.Millisecond)
	done := make(chan struct{})
	go func() { win.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung")
	}
	f.waitFor("surface destroy")
}

func TestNeverConfigured(t *testing.T) {
	f, c := newFake(t)
	f.start()
	f.c.Close()
	if _, err := openOn(c, "x", 10, 10); err == nil {
		t.Error("opened with no compositor")
	}
}

func TestSocketPath(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/7")
	t.Setenv("WAYLAND_DISPLAY", "")
	for in, want := range map[string]string{"": "/run/user/7/wayland-0", "wayland-1": "/run/user/7/wayland-1", "/tmp/w": "/tmp/w"} {
		if got, err := socketPath(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	t.Setenv("WAYLAND_DISPLAY", "w-9")
	if got, _ := socketPath(""); got != "/run/user/7/w-9" {
		t.Errorf("from env: %q", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, err := socketPath("wayland-0"); err == nil {
		t.Error("no runtime dir, no error")
	}
}

func TestWire(t *testing.T) {
	m := newMsg(7, 3).u32(1).str("abc").str("").str("abcd").i32(-2)
	b := m.bytes()
	id, op, body, rest, ok, err := split(append(b, 1, 2))
	if !ok || err != nil || id != 7 || op != 3 || len(rest) != 2 || len(b)%4 != 0 {
		t.Fatalf("split: %d %d %v %v %v", id, op, ok, err, rest)
	}
	a := &args{b: body}
	if a.u32() != 1 || a.str() != "abc" || a.str() != "" || a.str() != "abcd" || a.i32() != -2 || a.bad || len(a.b) != 0 {
		t.Error("round trip")
	}
	if a.u32(); !a.bad {
		t.Error("reading past the end isn't bad")
	}
	if s := newMsg(1, 0).str("a\x00b").bytes(); string(s[12:14]) != "ab" {
		t.Errorf("NUL kept: %q", s)
	}
	for _, bad := range [][]byte{{1, 0, 0, 0, 0, 0, 4, 0}, {1, 0, 0, 0, 0, 0, 9, 0, 0}} {
		if _, _, _, _, _, err := split(bad); err == nil {
			t.Errorf("split(%v) is fine", bad)
		}
	}
	if _, _, _, _, ok, _ := split([]byte{1, 0, 0, 0, 0, 0, 12, 0, 1}); ok {
		t.Error("a part message is whole")
	}
}

func TestParseKeymap(t *testing.T) {
	km, err := parseKeymap([]byte(testKeymap + "\x00"))
	if err != nil {
		t.Fatal(err)
	}
	for code, want := range map[uint32][2]uint32{9: {0xff1b, 0}, 11: {0xe9, '2'}, 24: {'a', 'A'}, 44: {'j', 'J'}, 50: {0, 0}} {
		if km[code] != want {
			t.Errorf("code %d: %#x, want %#x", code, km[code], want)
		}
	}
	for _, bad := range []string{"", "xkb_keymap {", "xkb_keycodes { <A> = 9; }; xkb_symbols { };", strings.Repeat("x", maxKeymap+1)} {
		if _, err := parseKeymap([]byte(bad)); err == nil {
			t.Errorf("%.30q parsed", bad)
		}
	}
	if len(usKeymap) < 60 || usKeymap[38] != [2]uint32{'a', 'A'} || usKeymap[23] != [2]uint32{0xff09, 0xfe20} {
		t.Errorf("US keymap: %d keys, a=%#x, tab=%#x", len(usKeymap), usKeymap[38], usKeymap[23])
	}
}

func FuzzKeymap(f *testing.F) {
	f.Add([]byte(testKeymap))
	f.Add([]byte("xkb_keycodes{<A>=9;alias <B>=<A>;};xkb_symbols{key <B>{[a]};};"))
	f.Fuzz(func(t *testing.T, b []byte) {
		km, err := parseKeymap(b)
		if err == nil && len(km) == 0 {
			t.Error("an empty keymap without an error")
		}
	})
}

// FuzzEvents: no event bytes from a compositor crash the window, whatever
// object they name.
func FuzzEvents(f *testing.F) {
	f.Add(newMsg(1, 0).u32(5).u32(2).str("x").bytes())
	f.Add(newMsg(9, 3).u32(1).u32(2).u32(30).u32(1).bytes())
	f.Add(newMsg(4, 0).u32(3).bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		win := &Window{x: newConn(nil), events: make(chan screen.Event, 1024), quit: make(chan struct{}),
			configured: make(chan struct{}), released: make(chan struct{}, 1), globals: map[string][2]uint32{}, keys: usKeymap}
		close(win.quit) // emit drops events instead of blocking
		hs := map[uint32]handler{1: win.onDisplay, 2: win.onRegistry, 3: win.onToplevel, 4: win.onPointer,
			5: win.onXDGSurface, 9: win.onKeyboard}
		win.firstSeen = true
		pop := func() (int, bool) { return -1, false }
		for rest := b; ; {
			id, op, body, r, ok, err := split(rest)
			if err != nil || !ok {
				break
			}
			rest = r
			if h := hs[id]; h != nil && id != 1 && id != 5 { // those two send replies
				h(op, &args{b: body}, pop)
			}
		}
		win.stopRepeat()
	})
}
