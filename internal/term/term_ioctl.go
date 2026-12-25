//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package term

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// state is the termios Raw found, put back as it was by Restore.
type state syscall.Termios

// winsize is struct winsize from <sys/ttycom.h> and <asm/termios.h>, the
// same four shorts on every system here.
type winsize struct{ Row, Col, Xpixel, Ypixel uint16 }

// onFd runs f on the file's descriptor without os.File.Fd, which would
// switch the descriptor to blocking mode and take it off the poller.
func onFd(f *os.File, op func(fd uintptr) error) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var opErr error
	if err := c.Control(func(fd uintptr) { opErr = op(fd) }); err != nil {
		return err
	}
	return opErr
}

// unsafe: termios and winsize go to the kernel by address, and syscall has
// no exported wrapper for these ioctls (golang.org/x/sys is not allowed).
func getTermios(f *os.File) (syscall.Termios, error) {
	var tio syscall.Termios
	err := onFd(f, func(fd uintptr) error { return ioctl(fd, reqGet, unsafe.Pointer(&tio)) })
	return tio, err
}

func setTermios(f *os.File, tio *syscall.Termios) error {
	return onFd(f, func(fd uintptr) error { return ioctl(fd, reqSet, unsafe.Pointer(tio)) })
}

// isTerminal asks for the termios, as isatty(3) does: a character device
// such as /dev/null answers ENOTTY.
func isTerminal(f *os.File) bool {
	_, err := getTermios(f)
	return err == nil
}

func makeRaw(t *Term) (state, error) {
	old, err := getTermios(t.in)
	if err != nil {
		return state{}, fmt.Errorf("term: get termios: %w", err)
	}
	raw := old
	// cfmakeraw(3), plus IEXTEN so Ctrl-V and Ctrl-O reach sumi; VMIN 1
	// and VTIME 0 make each read block until at least one byte arrives.
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := setTermios(t.in, &raw); err != nil {
		return state{}, fmt.Errorf("term: set termios: %w", err)
	}
	return state(old), nil
}

func restore(t *Term, s state) error {
	tio := syscall.Termios(s)
	if err := setTermios(t.in, &tio); err != nil {
		return fmt.Errorf("term: restore termios: %w", err)
	}
	return nil
}

func size(t *Term) (Size, error) {
	var ws winsize
	err := onFd(t.in, func(fd uintptr) error {
		return ioctl(fd, syscall.TIOCGWINSZ, unsafe.Pointer(&ws))
	})
	if err != nil {
		return Size{}, fmt.Errorf("term: TIOCGWINSZ: %w", err)
	}
	rows, cols := int(ws.Row), int(ws.Col)
	if rows == 0 || cols == 0 { // a pty nobody sized: assume the classic
		rows, cols = 24, 80
	}
	return Size{Cols: min(cols, maxDim), Rows: min(rows, maxDim)}, nil
}
