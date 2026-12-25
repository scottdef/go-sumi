//go:build windows

package term

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Console mode bits (wincon.h).
const (
	enableProcessedInput     = 0x0001
	enableLineInput          = 0x0002
	enableEchoInput          = 0x0004
	enableVTInput            = 0x0200
	enableProcessedOutput    = 0x0001
	enableVTProcessing       = 0x0004
	disableNewlineAutoReturn = 0x0008
)

// syscall exports GetConsoleMode but neither of these.
var (
	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	setConsoleMode             = kernel32.NewProc("SetConsoleMode")
	getConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

// consoleScreenBufferInfo is CONSOLE_SCREEN_BUFFER_INFO (wincon.h): five
// COORD/SMALL_RECT/WORD fields, all 16-bit, so Go lays it out the same.
type consoleScreenBufferInfo struct {
	sizeX, sizeY                           int16
	cursorX, cursorY                       int16
	attributes                             uint16
	left, top, right, bottom               int16
	maximumWindowSizeX, maximumWindowSizeY int16
}

// resizePoll is how often Resize re-reads the window: a console in VT
// input mode delivers no WINDOW_BUFFER_SIZE_EVENT to ReadFile.
const resizePoll = 500 * time.Millisecond

type state struct{ in, out uint32 }

// CTRL_CLOSE, LOGOFF and SHUTDOWN arrive as SIGTERM; Ctrl-Break as Interrupt.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func handle(f *os.File) syscall.Handle { return syscall.Handle(f.Fd()) }

func isTerminal(f *os.File) bool {
	var m uint32
	return syscall.GetConsoleMode(handle(f), &m) == nil
}

func setMode(h syscall.Handle, m uint32) error {
	if r, _, err := setConsoleMode.Call(uintptr(h), uintptr(m)); r == 0 {
		return fmt.Errorf("term: SetConsoleMode: %w", err)
	}
	return nil
}

func makeRaw(t *Term) (state, error) {
	var s state
	if err := syscall.GetConsoleMode(handle(t.in), &s.in); err != nil {
		return s, fmt.Errorf("term: GetConsoleMode(in): %w", err)
	}
	if err := syscall.GetConsoleMode(handle(t.out), &s.out); err != nil {
		return s, fmt.Errorf("term: GetConsoleMode(out): %w", err)
	}
	in := s.in&^(enableProcessedInput|enableLineInput|enableEchoInput) | enableVTInput
	if err := setMode(handle(t.in), in); err != nil {
		return s, err
	}
	out := s.out | enableProcessedOutput | enableVTProcessing
	if setMode(handle(t.out), out|disableNewlineAutoReturn) != nil {
		// Consoles before Windows 10 1607 refuse the extra bit.
		if err := setMode(handle(t.out), out); err != nil {
			setMode(handle(t.in), s.in)
			return s, err
		}
	}
	return s, nil
}

func restore(t *Term, s state) error {
	err1 := setMode(handle(t.in), s.in)
	err2 := setMode(handle(t.out), s.out)
	if err1 != nil {
		return err1
	}
	return err2
}

// unsafe: GetConsoleScreenBufferInfo fills its struct through a pointer.
func bufferInfo(f *os.File) (Size, error) {
	var info consoleScreenBufferInfo
	r, _, err := getConsoleScreenBufferInfo.Call(uintptr(handle(f)), uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return Size{}, fmt.Errorf("term: GetConsoleScreenBufferInfo: %w", err)
	}
	// The visible window, not the scrollback buffer.
	cols, rows := int(info.right-info.left)+1, int(info.bottom-info.top)+1
	if cols < 1 || rows < 1 {
		return Size{}, fmt.Errorf("term: console window %dx%d", cols, rows)
	}
	return Size{Cols: min(cols, maxDim), Rows: min(rows, maxDim)}, nil
}

// size reads the console window. If the output is not a console buffer
// (a VT-speaking pty such as ConPTY's other end), it falls back to asking
// over VT, which needs raw mode for the reply.
func size(t *Term) (Size, error) {
	if s, err := bufferInfo(t.out); err == nil {
		return s, nil
	}
	t.mu.Lock()
	raw := t.raw
	t.mu.Unlock()
	if !raw {
		return Size{Cols: 80, Rows: 24}, nil
	}
	return querySize(t)
}

// watchResize polls the window size, since no resize event reaches a
// VT-input console's reads. It never falls back to the VT query, which
// would race Read for the reply.
func watchResize(t *Term) {
	last, err := bufferInfo(t.out)
	if err != nil {
		return
	}
	go func() {
		tick := time.NewTicker(resizePoll)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				if s, err := bufferInfo(t.out); err == nil && s != last {
					last = s
					t.sendSize(s)
				}
			case <-t.quit:
				return
			}
		}
	}()
}
