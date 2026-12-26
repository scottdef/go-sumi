//go:build linux || freebsd || openbsd || netbsd || dragonfly

package wayland

import (
	"errors"
	"fmt"
	"image"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unicode"

	"sumi/internal/glass/screen"
	"sumi/internal/glass/shm"
	"sumi/internal/glass/xkey"
)

// waitTimeout bounds each wait for the compositor: a round trip, the
// first configure, a buffer's release.
const waitTimeout = 5 * time.Second

// releaseWait is how long Draw waits for the compositor to let go of the
// buffer before drawing into it anyway: a torn frame beats a hung one.
const releaseWait = 250 * time.Millisecond

// Opcodes, from wayland.xml, xdg-shell.xml and xdg-decoration.
const (
	displaySync, displayGetRegistry = 0, 1
	evDisplayError, evDisplayDelete = 0, 1
	registryBind                    = 0
	evGlobal, evGlobalRemove        = 0, 1
	compositorCreateSurface         = 0
	shmCreatePool                   = 0
	poolCreateBuffer, poolDestroy   = 0, 1
	bufferDestroy                   = 0
	surfaceDestroy, surfaceAttach   = 0, 1
	surfaceDamage, surfaceCommit    = 2, 6
	wmBaseDestroy, wmBaseGetSurface = 0, 2
	wmBasePong                      = 3
	xdgSurfaceDestroy               = 0
	xdgSurfaceGetToplevel           = 1
	xdgSurfaceAck                   = 4
	toplevelDestroy                 = 0
	toplevelTitle, toplevelAppID    = 2, 3
	seatPointer, seatKeyboard       = 0, 1
	decoGetToplevel, decoSetMode    = 1, 1

	formatXRGB8888 = 1
	decoServerSide = 2
)

// Window is a glass window on a Wayland compositor.
type Window struct {
	x      *conn
	events chan screen.Event
	quit   chan struct{}
	once   sync.Once

	compositor, shmID, wmBase, seat, deco uint32
	surface, xdgSurface, toplevel         uint32
	keyboard, pointer                     uint32

	configured chan struct{} // closed at the first configure
	released   chan struct{} // a buffer release, for a waiting Draw

	mu         sync.Mutex
	globals    map[string][2]uint32 // interface → name, version
	w, h       int
	pendW      int
	pendH      int
	buf        *buffer
	damage     image.Rectangle
	keys       keymap
	mods       uint32
	rate       int // key repeats per second; 0 is none
	delay      time.Duration
	repeat     *time.Timer
	repeatCode uint32
	px, py     float64
	axis       float64
	discrete   bool
	firstSeen  bool
}

// buffer is one wl_buffer and the shared memory behind it.
type buffer struct {
	id   uint32
	mem  *shm.Mem
	w, h int
	busy bool
}

var _ screen.Screen = (*Window)(nil)

// Open connects to display ("" for $WAYLAND_DISPLAY) and maps a w×h
// window titled title.
func Open(display, title string, w, h int) (*Window, error) {
	path, err := socketPath(display)
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("unix", path, waitTimeout)
	if err != nil {
		return nil, fmt.Errorf("wayland: %w", err)
	}
	return openOn(c.(*net.UnixConn), title, w, h)
}

// socketPath finds the compositor's socket: an absolute WAYLAND_DISPLAY,
// or a name in XDG_RUNTIME_DIR, wayland-0 by default.
func socketPath(display string) (string, error) {
	if display == "" {
		display = os.Getenv("WAYLAND_DISPLAY")
	}
	if display == "" {
		display = "wayland-0"
	}
	if filepath.IsAbs(display) {
		return display, nil
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", errors.New("wayland: XDG_RUNTIME_DIR is not set")
	}
	return filepath.Join(dir, display), nil
}

func openOn(c *net.UnixConn, title string, w, h int) (*Window, error) {
	win := &Window{x: newConn(c), events: make(chan screen.Event, 64), quit: make(chan struct{}),
		configured: make(chan struct{}), released: make(chan struct{}, 1), globals: map[string][2]uint32{},
		keys: usKeymap, rate: 25, delay: 600 * time.Millisecond}
	win.w, win.h = min(max(w, 1), 16384), min(max(h, 1), 16384)
	win.x.on(1, win.onDisplay)
	go func() {
		win.x.read()
		win.stopRepeat()
		close(win.events)
	}()
	if err := win.setUp(title); err != nil {
		win.Close()
		return nil, err
	}
	return win, nil
}

func (win *Window) setUp(title string) error {
	x := win.x
	reg := x.newID(win.onRegistry)
	x.send(newMsg(1, displayGetRegistry).u32(reg))
	if err := win.roundTrip(); err != nil {
		return err
	}
	bind := func(iface string, maxVersion uint32, h handler) uint32 {
		win.mu.Lock()
		g, ok := win.globals[iface]
		win.mu.Unlock()
		if !ok {
			return 0
		}
		v := min(g[1], maxVersion)
		id := x.newID(h)
		x.send(newMsg(reg, registryBind).u32(g[0]).str(iface).u32(v).u32(id))
		return id
	}
	win.compositor = bind("wl_compositor", 4, nil)
	win.shmID = bind("wl_shm", 1, nil)
	win.wmBase = bind("xdg_wm_base", 1, win.onWMBase)
	for _, need := range []struct {
		id   uint32
		name string
	}{{win.compositor, "wl_compositor"}, {win.shmID, "wl_shm"}, {win.wmBase, "xdg_wm_base"}} {
		if need.id == 0 {
			return fmt.Errorf("wayland: the compositor has no %s", need.name)
		}
	}
	win.seat = bind("wl_seat", 5, win.onSeat)
	win.deco = bind("zxdg_decoration_manager_v1", 1, nil)

	win.surface = x.newID(nil)
	x.send(newMsg(win.compositor, compositorCreateSurface).u32(win.surface))
	win.xdgSurface = x.newID(win.onXDGSurface)
	x.send(newMsg(win.wmBase, wmBaseGetSurface).u32(win.xdgSurface).u32(win.surface))
	win.toplevel = x.newID(win.onToplevel)
	x.send(newMsg(win.xdgSurface, xdgSurfaceGetToplevel).u32(win.toplevel))
	x.send(newMsg(win.toplevel, toplevelAppID).str("sumi"))
	win.SetTitle(title)
	if win.deco != 0 {
		// Ask for a title bar from the compositor, where it offers them
		// (KDE, sway); GNOME draws none for clients that draw none.
		d := x.newID(nil)
		x.send(newMsg(win.deco, decoGetToplevel).u32(d).u32(win.toplevel))
		x.send(newMsg(d, decoSetMode).u32(decoServerSide))
	}
	x.send(newMsg(win.surface, surfaceCommit))
	if err := x.flush(); err != nil {
		return err
	}
	select {
	case <-win.configured:
		return nil
	case <-x.done:
		return x.err
	case <-time.After(waitTimeout):
		return errors.New("wayland: the compositor never configured the window")
	}
}

// roundTrip waits until the compositor has handled every request so far.
func (win *Window) roundTrip() error {
	done := make(chan struct{})
	var cb uint32
	cb = win.x.newID(func(op uint16, a *args, _ func() (int, bool)) {
		if op == 0 {
			win.x.on(cb, nil)
			close(done)
		}
	})
	win.x.send(newMsg(1, displaySync).u32(cb))
	if err := win.x.flush(); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-win.x.done:
		return win.x.err
	case <-time.After(waitTimeout):
		return errors.New("wayland: the compositor did not answer")
	}
}

func (win *Window) onDisplay(op uint16, a *args, _ func() (int, bool)) {
	switch op {
	case evDisplayError:
		obj, code, text := a.u32(), a.u32(), a.str()
		win.x.stop(fmt.Errorf("wayland: protocol error %d on object %d: %s", code, obj, text))
	case evDisplayDelete:
		win.x.on(a.u32(), nil)
	}
}

func (win *Window) onRegistry(op uint16, a *args, _ func() (int, bool)) {
	if op != evGlobal {
		return
	}
	name, iface, v := a.u32(), a.str(), a.u32()
	if a.bad {
		return
	}
	win.mu.Lock()
	if _, dup := win.globals[iface]; !dup {
		win.globals[iface] = [2]uint32{name, v}
	}
	win.mu.Unlock()
}

func (win *Window) onWMBase(op uint16, a *args, _ func() (int, bool)) {
	if op == 0 { // ping
		win.x.send(newMsg(win.wmBase, wmBasePong).u32(a.u32()))
		win.x.flush()
	}
}

func (win *Window) onXDGSurface(op uint16, a *args, _ func() (int, bool)) {
	if op != 0 {
		return
	}
	serial := a.u32()
	win.x.send(newMsg(win.xdgSurface, xdgSurfaceAck).u32(serial))
	win.x.flush()
	win.mu.Lock()
	w, h := win.pendW, win.pendH
	changed := w > 0 && h > 0 && (w != win.w || h != win.h)
	if changed {
		win.w, win.h = w, h
		// The old size's buffer is no use now; letting it go before the
		// relayout keeps it out of the peak.
		if b := win.buf; b != nil {
			win.x.send(newMsg(b.id, bufferDestroy))
			b.mem.Close()
			win.buf = nil
		}
	}
	first := !win.firstSeen
	win.firstSeen = true
	win.mu.Unlock()
	if first {
		close(win.configured)
	} else if changed {
		win.emit(screen.Event{Kind: screen.Resize, W: w, H: h})
	}
}

func (win *Window) onToplevel(op uint16, a *args, _ func() (int, bool)) {
	switch op {
	case 0: // configure: the size to take at the surface configure that follows
		w, h := a.i32(), a.i32()
		if a.bad {
			return
		}
		win.mu.Lock()
		win.pendW, win.pendH = min(max(int(w), 0), 16384), min(max(int(h), 0), 16384)
		win.mu.Unlock()
	case 1:
		win.emit(screen.Event{Kind: screen.Quit})
	}
}

func (win *Window) onSeat(op uint16, a *args, _ func() (int, bool)) {
	if op != 0 {
		return
	}
	caps := a.u32()
	if caps&1 != 0 && win.pointer == 0 {
		win.pointer = win.x.newID(win.onPointer)
		win.x.send(newMsg(win.seat, seatPointer).u32(win.pointer))
	}
	if caps&2 != 0 && win.keyboard == 0 {
		win.keyboard = win.x.newID(win.onKeyboard)
		win.x.send(newMsg(win.seat, seatKeyboard).u32(win.keyboard))
	}
	win.x.flush()
}

func (win *Window) onKeyboard(op uint16, a *args, fds func() (int, bool)) {
	switch op {
	case 0: // keymap: format, fd, size
		format, size := a.u32(), a.u32()
		fd, ok := fds()
		if !ok {
			return
		}
		defer syscall.Close(fd)
		if format != 1 || size == 0 || size > maxKeymap {
			return
		}
		b, err := syscall.Mmap(fd, 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
		if err != nil {
			return
		}
		km, err := parseKeymap(b)
		syscall.Munmap(b)
		if err == nil {
			win.mu.Lock()
			win.keys = km
			win.mu.Unlock()
		}
	case 2: // leave
		win.stopRepeat()
	case 3: // key: serial, time, key, state
		a.u32()
		a.u32()
		code, state := a.u32()+8, a.u32()
		if a.bad {
			return
		}
		if state == 0 {
			win.mu.Lock()
			if win.repeatCode == code {
				win.stopRepeatLocked()
			}
			win.mu.Unlock()
			return
		}
		k, ok := win.key(code)
		if !ok {
			return
		}
		win.emit(screen.Event{Kind: screen.KeyPress, Key: k})
		win.startRepeat(code, k)
	case 4: // modifiers: serial, depressed, latched, locked, group
		a.u32()
		dep, lat, lock := a.u32(), a.u32(), a.u32()
		win.mu.Lock()
		win.mods = (dep|lat)&^modLock | lock&modLock
		win.mu.Unlock()
	case 5: // repeat_info: rate, delay
		rate, delay := a.i32(), a.i32()
		if a.bad {
			return
		}
		win.mu.Lock()
		win.rate = min(max(int(rate), 0), 100)
		win.delay = time.Duration(min(max(delay, 0), 5000)) * time.Millisecond
		win.mu.Unlock()
	}
}

// Modifier bits as libxkbcommon numbers the real modifiers.
const (
	modShift = 1 << 0
	modLock  = 1 << 1
	modCtrl  = 1 << 2
)

// key is the key that an XKB keycode makes with the modifiers held.
func (win *Window) key(code uint32) (screen.Key, bool) {
	win.mu.Lock()
	syms, ok := win.keys[code]
	mods := win.mods
	win.mu.Unlock()
	if !ok {
		return screen.Key{}, false
	}
	shift := mods&modShift != 0
	level := shift
	// Caps Lock shifts a key whose two levels are a letter's cases, as
	// XKB's automatic ALPHABETIC type does.
	if r := xkey.Rune(syms[0]); mods&modLock != 0 && unicode.IsLower(r) && unicode.ToUpper(r) == xkey.Rune(syms[1]) {
		level = !level
	}
	sym := syms[0]
	if level && syms[1] != 0 {
		sym = syms[1]
	}
	return xkey.Key(sym, shift, mods&modCtrl != 0)
}

// startRepeat repeats k while its key is held: clients repeat keys
// themselves under Wayland.
func (win *Window) startRepeat(code uint32, k screen.Key) {
	win.mu.Lock()
	defer win.mu.Unlock()
	win.stopRepeatLocked()
	if win.rate == 0 {
		return
	}
	win.repeatCode = code
	every := time.Second / time.Duration(win.rate)
	var t *time.Timer
	t = time.AfterFunc(win.delay, func() {
		win.mu.Lock()
		live := win.repeat == t
		win.mu.Unlock()
		if !live {
			return
		}
		win.emit(screen.Event{Kind: screen.KeyPress, Key: k})
		win.mu.Lock()
		if win.repeat == t {
			t.Reset(every)
		}
		win.mu.Unlock()
	})
	win.repeat = t
}

func (win *Window) stopRepeat() {
	win.mu.Lock()
	win.stopRepeatLocked()
	win.mu.Unlock()
}

func (win *Window) stopRepeatLocked() {
	if win.repeat != nil {
		win.repeat.Stop()
		win.repeat = nil
	}
	win.repeatCode = 0
}

// The wheel: one notch is 10 units of axis in libinput's compositors; v5
// seats also say how many notches.
const axisStep = 10

func (win *Window) onPointer(op uint16, a *args, _ func() (int, bool)) {
	switch op {
	case 0: // enter: serial, surface, x, y
		a.u32()
		a.u32()
		x, y := a.fixed(), a.fixed()
		win.mu.Lock()
		win.px, win.py, win.axis = x, y, 0
		win.mu.Unlock()
	case 2: // motion: time, x, y
		a.u32()
		x, y := a.fixed(), a.fixed()
		win.mu.Lock()
		win.px, win.py = x, y
		win.mu.Unlock()
	case 3: // button: serial, time, button, state
		a.u32()
		a.u32()
		b, state := a.u32(), a.u32()
		if a.bad || state != 1 {
			return
		}
		n := map[uint32]int{0x110: 1, 0x112: 2, 0x111: 3}[b]
		if n == 0 {
			return
		}
		win.mu.Lock()
		x, y := fixedToInt(win.px), fixedToInt(win.py)
		win.mu.Unlock()
		win.emit(screen.Event{Kind: screen.Click, X: x, Y: y, Button: n})
	case 4: // axis: time, axis, value
		a.u32()
		axis, v := a.u32(), a.fixed()
		if a.bad || axis != 0 {
			return
		}
		win.mu.Lock()
		if win.discrete {
			win.discrete = false
			win.mu.Unlock()
			return
		}
		win.axis += v
		n := int(win.axis / axisStep)
		win.axis -= float64(n * axisStep)
		x := fixedToInt(win.px)
		win.mu.Unlock()
		win.scroll(n, x)
	case 8: // axis_discrete: axis, notches; the axis event that follows repeats it
		axis, n := a.u32(), a.i32()
		if a.bad || axis != 0 {
			return
		}
		win.mu.Lock()
		win.discrete = true
		x := fixedToInt(win.px)
		win.mu.Unlock()
		win.scroll(int(max(min(n, 100), -100)), x)
	}
}

func (win *Window) scroll(n, x int) {
	for ; n > 0; n-- {
		win.emit(screen.Event{Kind: screen.Scroll, X: x, Y: 1})
	}
	for ; n < 0; n++ {
		win.emit(screen.Event{Kind: screen.Scroll, X: x, Y: -1})
	}
}

// emit sends e unless the window is closing, when nobody may read.
func (win *Window) emit(e screen.Event) {
	select {
	case win.events <- e:
	case <-win.quit:
	case <-win.x.done:
	}
}

// SetTitle names the window.
func (win *Window) SetTitle(title string) {
	win.x.send(newMsg(win.toplevel, toplevelTitle).str(title))
}

// Size is the window's current size.
func (win *Window) Size() (int, int) {
	win.mu.Lock()
	defer win.mu.Unlock()
	return win.w, win.h
}

func (win *Window) Events() <-chan screen.Event { return win.events }

// Draw copies strip into the window's buffer, first waiting a moment for
// the compositor to finish reading the last frame from it.
func (win *Window) Draw(strip *image.RGBA) error {
	win.mu.Lock()
	defer win.mu.Unlock()
	select {
	case <-win.x.done:
		return win.x.err
	default:
	}
	if err := win.ensureBuffer(); err != nil {
		return err
	}
	b := win.buf
	if b.busy {
		win.mu.Unlock()
		select {
		case <-win.released:
		case <-time.After(releaseWait):
		case <-win.x.done:
		}
		win.mu.Lock()
		b = win.buf
		b.busy = false
	}
	r := strip.Rect.Intersect(image.Rect(0, 0, b.w, b.h))
	if r.Empty() {
		return nil
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := strip.Pix[strip.PixOffset(r.Min.X, y):strip.PixOffset(r.Max.X, y)]
		dst := b.mem.B[(y*b.w+r.Min.X)*4:]
		for i := 0; i+3 < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0xff
		}
	}
	win.damage = win.damage.Union(r)
	return nil
}

// ensureBuffer makes the buffer match the window's size.
func (win *Window) ensureBuffer() error {
	if b := win.buf; b != nil && b.w == win.w && b.h == win.h {
		return nil
	}
	w, h := win.w, win.h
	mem, err := shm.New(w * h * 4)
	if err != nil {
		return fmt.Errorf("wayland: %w", err)
	}
	if old := win.buf; old != nil {
		win.x.send(newMsg(old.id, bufferDestroy))
		old.mem.Close()
	}
	x := win.x
	pool := x.newID(nil)
	x.send(newMsg(win.shmID, shmCreatePool).u32(pool).fd(int(mem.File.Fd())).i32(int32(w * h * 4)))
	b := &buffer{mem: mem, w: w, h: h}
	b.id = x.newID(func(op uint16, _ *args, _ func() (int, bool)) {
		if op == 0 { // release
			win.mu.Lock()
			b.busy = false
			win.mu.Unlock()
			select {
			case win.released <- struct{}{}:
			default:
			}
		}
	})
	x.send(newMsg(pool, poolCreateBuffer).u32(b.id).i32(0).i32(int32(w)).i32(int32(h)).i32(int32(w * 4)).u32(formatXRGB8888))
	x.send(newMsg(pool, poolDestroy))
	// The descriptor must reach the compositor before the memory is
	// unmapped or replaced, so it goes now.
	if err := x.flush(); err != nil {
		return err
	}
	win.buf = b
	win.damage = image.Rectangle{}
	return nil
}

// Flush shows what was drawn since the last Flush.
func (win *Window) Flush() error {
	win.mu.Lock()
	if b := win.buf; b != nil && !win.damage.Empty() {
		d := win.damage
		win.x.send(newMsg(win.surface, surfaceAttach).u32(b.id).i32(0).i32(0))
		win.x.send(newMsg(win.surface, surfaceDamage).i32(int32(d.Min.X)).i32(int32(d.Min.Y)).i32(int32(d.Dx())).i32(int32(d.Dy())))
		win.x.send(newMsg(win.surface, surfaceCommit))
		b.busy = true
		win.damage = image.Rectangle{}
		select { // a release from before this commit is stale
		case <-win.released:
		default:
		}
	}
	win.mu.Unlock()
	return win.x.flush()
}

// Close destroys the window and ends the connection.
func (win *Window) Close() error {
	win.once.Do(func() {
		close(win.quit)
		win.stopRepeat()
		x := win.x
		if win.toplevel != 0 {
			x.send(newMsg(win.toplevel, toplevelDestroy))
		}
		if win.xdgSurface != 0 {
			x.send(newMsg(win.xdgSurface, xdgSurfaceDestroy))
		}
		if win.surface != 0 {
			x.send(newMsg(win.surface, surfaceDestroy))
		}
		x.close()
		win.mu.Lock()
		if win.buf != nil {
			win.buf.mem.Close()
			win.buf = nil
		}
		win.mu.Unlock()
	})
	return nil
}
