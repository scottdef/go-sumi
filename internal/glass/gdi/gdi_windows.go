package gdi

// unsafe: Win32 takes structures and buffers by address. Every
// unsafe.Pointer here becomes a uintptr inside the call expression, as
// rule 4 of package unsafe requires, and the memory is Go memory kept
// alive across the call.

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"sumi/internal/glass/screen"
)

// user32, gdi32 and kernel32 are KnownDLLs, which Windows loads only
// from System32, so loading them by name can't pick up a planted copy.
var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassExW  = user32.NewProc("RegisterClassExW")
	pCreateWindowExW   = user32.NewProc("CreateWindowExW")
	pDefWindowProcW    = user32.NewProc("DefWindowProcW")
	pDestroyWindow     = user32.NewProc("DestroyWindow")
	pGetMessageW       = user32.NewProc("GetMessageW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pDispatchMessageW  = user32.NewProc("DispatchMessageW")
	pPostQuitMessage   = user32.NewProc("PostQuitMessage")
	pPostMessageW      = user32.NewProc("PostMessageW")
	pSetWindowTextW    = user32.NewProc("SetWindowTextW")
	pGetClientRect     = user32.NewProc("GetClientRect")
	pAdjustWindowRect  = user32.NewProc("AdjustWindowRect")
	pGetDC             = user32.NewProc("GetDC")
	pReleaseDC         = user32.NewProc("ReleaseDC")
	pBeginPaint        = user32.NewProc("BeginPaint")
	pEndPaint          = user32.NewProc("EndPaint")
	pLoadCursorW       = user32.NewProc("LoadCursorW")
	pGetKeyState       = user32.NewProc("GetKeyState")
	pSetDIBitsToDevice = gdi32.NewProc("SetDIBitsToDevice")
	pGdiFlush          = gdi32.NewProc("GdiFlush")
	pGetModuleHandleW  = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy     = 0x0002
	wmSize        = 0x0005
	wmPaint       = 0x000f
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmKeyDown     = 0x0100
	wmChar        = 0x0102
	wmLButtonDown = 0x0201
	wmRButtonDown = 0x0204
	wmMButtonDown = 0x0207
	wmMouseWheel  = 0x020a
	wmApp         = 0x8000
	wmAppTitle    = wmApp + 1
	wmAppClose    = wmApp + 2

	wsOverlappedWindow   = 0x00cf0000
	wsVisible            = 0x10000000
	cwUseDefault         = 0x80000000
	csHRedraw, csVRedraw = 0x2, 0x1
	idcArrow             = 32512
	vkShift              = 0x10
	sizeMinimized        = 1
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type point struct{ x, y int32 }

type rect struct{ left, top, right, bottom int32 }

type msgT struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type paintStruct struct {
	hdc       uintptr
	erase     int32
	paint     rect
	restore   int32
	incUpdate int32
	reserved  [32]byte
}

type bitmapInfo struct {
	size          uint32
	width, height int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPPM, yPPM    int32
	clrUsed       uint32
	clrImportant  uint32
	colors        [4]byte
}

// Window is glass's Win32 window. Its messages are handled on one locked
// OS thread, as Win32 requires of the thread that made the window.
type Window struct {
	hwnd   uintptr
	events chan screen.Event
	quit   chan struct{}
	done   chan struct{}
	once   sync.Once

	mu    sync.Mutex
	w, h  int
	title string
	buf   []byte

	// The window thread's own.
	chars chars
	wheel wheel
}

var _ screen.Screen = (*Window)(nil)

var (
	classOnce sync.Once
	classErr  error
	className = syscall.StringToUTF16Ptr("sumi-glass")
	wndProcCB = syscall.NewCallback(wndProc)

	winsMu   sync.Mutex
	wins     = map[uintptr]*Window{}
	creating *Window // the window CreateWindowExW is making, before it has a handle
)

func register() error {
	classOnce.Do(func() {
		inst, _, _ := pGetModuleHandleW.Call(0)
		cursor, _, _ := pLoadCursorW.Call(0, idcArrow)
		wc := wndClassEx{style: csHRedraw | csVRedraw, wndProc: wndProcCB, instance: inst, cursor: cursor, className: className}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			classErr = fmt.Errorf("gdi: RegisterClassEx: %w", err)
		}
	})
	return classErr
}

// Open makes and shows a window with a w×h inside.
func Open(title string, w, h int) (*Window, error) {
	win := &Window{events: make(chan screen.Event, 64), quit: make(chan struct{}), done: make(chan struct{}), title: title}
	ready := make(chan error, 1)
	go win.loop(min(max(w, 1), 16384), min(max(h, 1), 16384), ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return win, nil
}

func (win *Window) loop(w, h int, ready chan<- error) {
	runtime.LockOSThread()
	defer close(win.done)
	defer close(win.events)
	if err := register(); err != nil {
		ready <- err
		return
	}
	r := rect{0, 0, int32(w), int32(h)}
	pAdjustWindowRect.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0)
	t, err := syscall.UTF16PtrFromString(win.title)
	if err != nil {
		t = syscall.StringToUTF16Ptr("sumi glass")
	}
	inst, _, _ := pGetModuleHandleW.Call(0)
	winsMu.Lock()
	creating = win
	winsMu.Unlock()
	hwnd, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(t)),
		wsOverlappedWindow|wsVisible, cwUseDefault, cwUseDefault, uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0, 0, inst, 0)
	winsMu.Lock()
	creating = nil
	if hwnd != 0 {
		wins[hwnd] = win
	}
	winsMu.Unlock()
	if hwnd == 0 {
		ready <- fmt.Errorf("gdi: CreateWindowEx: %w", err)
		return
	}
	var cr rect
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	win.mu.Lock()
	win.hwnd = hwnd
	if cr.right > 0 && cr.bottom > 0 {
		win.w, win.h = int(cr.right), int(cr.bottom)
	} else {
		win.w, win.h = w, h
	}
	win.mu.Unlock()
	ready <- nil
	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 { // WM_QUIT, or an error
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	winsMu.Lock()
	delete(wins, hwnd)
	winsMu.Unlock()
}

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	winsMu.Lock()
	win := wins[hwnd]
	if win == nil {
		win = creating
	}
	winsMu.Unlock()
	if win != nil {
		if r, ok := win.handle(hwnd, uint32(msg), wparam, lparam); ok {
			return r
		}
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

// handle is one message on the window thread; false sends it on to
// DefWindowProc.
func (win *Window) handle(hwnd uintptr, msg uint32, wparam, lparam uintptr) (uintptr, bool) {
	switch msg {
	case wmClose:
		win.emit(screen.Event{Kind: screen.Quit})
		return 0, true // the program decides; Close destroys
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0, true
	case wmEraseBkgnd:
		return 1, true // glass paints every pixel
	case wmSize:
		w, h := int(lparam&0xffff), int(lparam>>16&0xffff)
		if wparam == sizeMinimized || w == 0 || h == 0 {
			return 0, true
		}
		win.mu.Lock()
		changed := w != win.w || h != win.h
		win.w, win.h = w, h
		win.mu.Unlock()
		if changed {
			win.emit(screen.Event{Kind: screen.Resize, W: w, H: h})
		}
		return 0, true
	case wmPaint:
		var ps paintStruct
		pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		p := ps.paint
		if p.right > p.left && p.bottom > p.top {
			win.emit(screen.Event{Kind: screen.Expose, X: int(p.left), Y: int(p.top), W: int(p.right - p.left), H: int(p.bottom - p.top)})
		}
		return 0, true
	case wmKeyDown:
		s, _, _ := pGetKeyState.Call(vkShift)
		if k, ok := vkKey(wparam, int16(s) < 0); ok {
			win.emit(screen.Event{Kind: screen.KeyPress, Key: k})
			return 0, true
		}
	case wmChar:
		if k, ok := win.chars.key(uint16(wparam)); ok {
			win.emit(screen.Event{Kind: screen.KeyPress, Key: k})
		}
		return 0, true
	case wmLButtonDown, wmRButtonDown, wmMButtonDown:
		x, y := xy(lparam)
		b := map[uint32]int{wmLButtonDown: 1, wmMButtonDown: 2, wmRButtonDown: 3}[msg]
		win.emit(screen.Event{Kind: screen.Click, X: x, Y: y, Button: b})
		return 0, true
	case wmMouseWheel:
		n := win.wheel.notches(int16(wparam >> 16 & 0xffff))
		for ; n > 0; n-- {
			win.emit(screen.Event{Kind: screen.Scroll, Y: 1})
		}
		for ; n < 0; n++ {
			win.emit(screen.Event{Kind: screen.Scroll, Y: -1})
		}
		return 0, true
	case wmAppTitle:
		win.mu.Lock()
		t := win.title
		win.mu.Unlock()
		if p, err := syscall.UTF16PtrFromString(t); err == nil {
			pSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
		}
		return 0, true
	case wmAppClose:
		pDestroyWindow.Call(hwnd)
		return 0, true
	}
	return 0, false
}

// emit sends e unless the window is closing, when nobody may read.
func (win *Window) emit(e screen.Event) {
	select {
	case win.events <- e:
	case <-win.quit:
	}
}

// SetTitle names the window. The window thread does it: SetWindowText
// from here would wait on that thread, which may be waiting on us.
func (win *Window) SetTitle(title string) {
	win.mu.Lock()
	win.title = title
	hwnd := win.hwnd
	win.mu.Unlock()
	pPostMessageW.Call(hwnd, wmAppTitle, 0, 0)
}

// Size is the window's inside.
func (win *Window) Size() (int, int) {
	win.mu.Lock()
	defer win.mu.Unlock()
	return win.w, win.h
}

func (win *Window) Events() <-chan screen.Event { return win.events }

// Draw puts strip in the window with SetDIBitsToDevice. Windows keeps no
// copy: a covered part comes back as an Expose to redraw.
func (win *Window) Draw(strip *image.RGBA) error {
	win.mu.Lock()
	defer win.mu.Unlock()
	select {
	case <-win.done:
		return errors.New("gdi: the window is closed")
	default:
	}
	r := strip.Rect.Intersect(image.Rect(0, 0, win.w, win.h))
	if r.Empty() {
		return nil
	}
	win.buf = stripPixels(win.buf, strip, r)
	bi := bitmapInfo{width: int32(r.Dx()), height: -int32(r.Dy()), planes: 1, bitCount: 32} // negative: top-down
	bi.size = uint32(unsafe.Sizeof(bi) - unsafe.Sizeof(bi.colors))
	hdc, _, _ := pGetDC.Call(win.hwnd)
	if hdc == 0 {
		return errors.New("gdi: GetDC failed")
	}
	defer pReleaseDC.Call(win.hwnd, hdc)
	n, _, err := pSetDIBitsToDevice.Call(hdc, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()),
		0, 0, 0, uintptr(r.Dy()), uintptr(unsafe.Pointer(&win.buf[0])), uintptr(unsafe.Pointer(&bi)), 0)
	if n == 0 {
		return fmt.Errorf("gdi: SetDIBitsToDevice: %w", err)
	}
	return nil
}

// Flush sends GDI's batched calls.
func (win *Window) Flush() error {
	pGdiFlush.Call()
	return nil
}

// Close destroys the window and waits for its thread to finish.
func (win *Window) Close() error {
	win.once.Do(func() {
		close(win.quit)
		win.mu.Lock()
		hwnd := win.hwnd
		win.mu.Unlock()
		pPostMessageW.Call(hwnd, wmAppClose, 0, 0)
		<-win.done
	})
	return nil
}
