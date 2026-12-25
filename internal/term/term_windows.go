//go:build windows

package term

import (
	"fmt"
	"os"
	"syscall"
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

// SetConsoleMode takes only integers, so calling it through the DLL needs
// no unsafe; syscall exports GetConsoleMode but not this one.
var setConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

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

// size asks the console over VT, since GetConsoleScreenBufferInfo fills a
// struct through a pointer. It needs raw mode for the reply.
func size(t *Term) (Size, error) {
	t.mu.Lock()
	raw := t.raw
	t.mu.Unlock()
	if !raw {
		return Size{Cols: 80, Rows: 24}, nil
	}
	return querySize(t)
}

// watchResize does nothing: a VT-input console reports no resizes.
func watchResize(t *Term) {}
