//go:build linux || freebsd || openbsd || netbsd || dragonfly

package wayland

import (
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"sumi/internal/glass/shm"
)

// fake is a compositor that speaks just enough protocol for the tests:
// it hands out globals, answers syncs, configures the window, maps the
// shm pool and records what each commit shows.
type fake struct {
	t  testing.TB
	c  *net.UnixConn
	mu sync.Mutex
	wm sync.Mutex // writes

	ifaces   map[uint32]string // client object → interface
	ids      map[string]uint32 // interface → client object
	title    string
	appID    string
	acked    []uint32
	pongs    []uint32
	decoMode uint32
	pools    map[uint32][]byte
	buffers  map[uint32]fbuf
	attached uint32
	damage   [4]int32
	commits  chan frame
	requests chan string

	noSeat   bool
	globals  []global
	keymap   string
	noDeco   bool
	serial   uint32
	released int
}

type fbuf struct {
	pool              uint32
	off, w, h, stride int32
	format            uint32
}

type frame struct {
	w, h   int
	pix    []byte
	damage [4]int32
}

func newFake(t testing.TB) (*fake, *net.UnixConn) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "sock")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		return c.(*net.UnixConn)
	}
	f := &fake{t: t, c: conn(fds[0]), ifaces: map[uint32]string{1: "wl_display"}, ids: map[string]uint32{},
		pools: map[uint32][]byte{}, buffers: map[uint32]fbuf{}, commits: make(chan frame, 16),
		requests: make(chan string, 256), serial: 100, globals: defaultGlobals}
	t.Cleanup(func() { f.c.Close() })
	return f, conn(fds[1])
}

func (f *fake) start() { go f.serve() }

// event sends one event to object id.
func (f *fake) event(id uint32, op uint16, build func(m *msg)) {
	m := newMsg(id, op)
	if build != nil {
		build(m)
	}
	var oob []byte
	if len(m.fds) > 0 {
		oob = syscall.UnixRights(m.fds...)
	}
	f.wm.Lock()
	defer f.wm.Unlock()
	f.c.WriteMsgUnix(m.bytes(), oob, nil)
}

func (f *fake) id(iface string) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ids[iface]
}

func (f *fake) serve() {
	var fdq []int
	buf := make([]byte, 0, 1<<17)
	oob := make([]byte, syscall.CmsgSpace(28*4))
	for {
		n, oobn, _, _, err := f.c.ReadMsgUnix(buf[len(buf):cap(buf)], oob)
		if oobn > 0 {
			fdq = append(fdq, parseRights(oob[:oobn])...)
		}
		buf = buf[:len(buf)+max(n, 0)]
		rest := buf
		for {
			id, op, body, r, ok, perr := split(rest)
			if perr != nil || !ok {
				break
			}
			rest = r
			f.request(id, op, &args{b: body}, func() int { fd := fdq[0]; fdq = fdq[1:]; return fd })
		}
		buf = buf[:copy(buf, rest)]
		if err != nil {
			return
		}
	}
}

type global struct {
	iface string
	v     uint32
}

var defaultGlobals = []global{{"wl_compositor", 4}, {"wl_shm", 1}, {"xdg_wm_base", 2}, {"wl_seat", 5}, {"zxdg_decoration_manager_v1", 1}, {"wl_output", 3}}

func (f *fake) request(id uint32, op uint16, a *args, fd func() int) {
	f.mu.Lock()
	iface := f.ifaces[id]
	f.mu.Unlock()
	note := func(s string) {
		select {
		case f.requests <- s:
		default:
		}
	}
	newObj := func(iface string) uint32 {
		n := a.u32()
		f.mu.Lock()
		f.ifaces[n] = iface
		f.ids[iface] = n
		f.mu.Unlock()
		return n
	}
	switch iface + "." + string(rune('0'+op)) {
	case "wl_display.0": // sync
		cb := a.u32()
		f.event(cb, 0, func(m *msg) { m.u32(0) })
		f.event(1, evDisplayDelete, func(m *msg) { m.u32(cb) })
	case "wl_display.1":
		reg := newObj("wl_registry")
		for i, g := range f.globals {
			if (g.iface == "wl_seat" && f.noSeat) || (g.iface == "zxdg_decoration_manager_v1" && f.noDeco) {
				continue
			}
			f.event(reg, evGlobal, func(m *msg) { m.u32(uint32(i + 1)).str(g.iface).u32(g.v) })
		}
	case "wl_registry.0":
		a.u32()
		name, v := a.str(), a.u32()
		n := newObj(name)
		note("bind " + name + " v" + string(rune('0'+v)))
		if name == "wl_seat" {
			f.event(n, 0, func(m *msg) { m.u32(3) })
		}
	case "wl_compositor.0":
		newObj("wl_surface")
	case "wl_shm.0":
		pool := a.u32()
		size := a.i32()
		b, err := syscall.Mmap(fd(), 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
		if err != nil {
			f.t.Error(err)
			return
		}
		f.mu.Lock()
		f.ifaces[pool] = "wl_shm_pool"
		f.pools[pool] = b
		f.mu.Unlock()
	case "wl_shm_pool.0":
		b := fbuf{pool: id}
		n := a.u32()
		b.off, b.w, b.h, b.stride, b.format = a.i32(), a.i32(), a.i32(), a.i32(), a.u32()
		f.mu.Lock()
		f.ifaces[n] = "wl_buffer"
		f.buffers[n] = b
		f.mu.Unlock()
	case "wl_buffer.0":
		note("buffer destroy")
	case "wl_surface.1":
		f.mu.Lock()
		f.attached = a.u32()
		f.mu.Unlock()
	case "wl_surface.2":
		f.mu.Lock()
		f.damage = [4]int32{a.i32(), a.i32(), a.i32(), a.i32()}
		f.mu.Unlock()
	case "wl_surface.6":
		f.commit()
	case "wl_surface.0":
		note("surface destroy")
	case "xdg_wm_base.2":
		newObj("xdg_surface")
	case "xdg_wm_base.3":
		f.mu.Lock()
		f.pongs = append(f.pongs, a.u32())
		f.mu.Unlock()
		note("pong")
	case "xdg_surface.1":
		newObj("xdg_toplevel")
	case "xdg_surface.4":
		f.mu.Lock()
		f.acked = append(f.acked, a.u32())
		f.mu.Unlock()
		note("ack")
	case "xdg_toplevel.2":
		f.mu.Lock()
		f.title = a.str()
		f.mu.Unlock()
		note("title")
	case "xdg_toplevel.3":
		f.mu.Lock()
		f.appID = a.str()
		f.mu.Unlock()
	case "wl_seat.0":
		newObj("wl_pointer")
	case "wl_seat.1":
		kb := newObj("wl_keyboard")
		if f.keymap != "" {
			mem, err := shm.New(len(f.keymap) + 1)
			if err != nil {
				f.t.Error(err)
				return
			}
			copy(mem.B, f.keymap)
			f.event(kb, 0, func(m *msg) { m.u32(1).fd(int(mem.File.Fd())).u32(uint32(len(f.keymap) + 1)) })
			mem.Close()
		}
		f.event(kb, 5, func(m *msg) { m.i32(0).i32(0) }) // no repeat, unless a test asks
		note("keyboard")
	case "zxdg_decoration_manager_v1.1":
		newObj("zxdg_toplevel_decoration_v1")
	case "zxdg_toplevel_decoration_v1.1":
		f.mu.Lock()
		f.decoMode = a.u32()
		f.mu.Unlock()
	}
}

// commit configures the window at its first commit and records a frame at
// each commit with a buffer, which it then releases.
func (f *fake) commit() {
	f.mu.Lock()
	buf, attached := f.buffers[f.attached], f.attached
	pool := f.pools[buf.pool]
	f.attached = 0
	d := f.damage
	f.mu.Unlock()
	if attached == 0 {
		f.configure(0, 0)
		return
	}
	pix := make([]byte, int(buf.h)*int(buf.stride))
	copy(pix, pool[buf.off:])
	f.commits <- frame{w: int(buf.w), h: int(buf.h), pix: pix, damage: d}
	f.event(attached, 0, nil)
}

// configure asks for a size (0 is the client's choice).
func (f *fake) configure(w, h int32) {
	f.mu.Lock()
	f.serial++
	s := f.serial
	f.mu.Unlock()
	f.event(f.id("xdg_toplevel"), 0, func(m *msg) { m.i32(w).i32(h).u32(4).u32(4) }) // states: [activated]
	f.event(f.id("xdg_surface"), 0, func(m *msg) { m.u32(s) })
}

func (f *fake) waitFor(want string) {
	f.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case got := <-f.requests:
			if got == want {
				return
			}
		case <-deadline:
			f.t.Fatalf("no %q request", want)
		}
	}
}
