package fb

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe" // the fb ioctls fill kernel structs through a pointer (D5)
)

// The fbdev ioctls and structs, from linux/fb.h.
const (
	fbiogetVScreenInfo = 0x4600
	fbiogetFScreenInfo = 0x4602

	visualTrueColor   = 2
	visualDirectColor = 4
)

type bitfield struct{ Offset, Length, MSBRight uint32 }

type varInfo struct {
	XRes, YRes, XResVirtual, YResVirtual uint32
	XOffset, YOffset                     uint32
	BitsPerPixel, Grayscale              uint32
	Red, Green, Blue, Transp             bitfield
	NonStd, Activate, Height, Width      uint32
	AccelFlags, PixClock                 uint32
	LeftMargin, RightMargin              uint32
	UpperMargin, LowerMargin             uint32
	HSyncLen, VSyncLen, Sync, VMode      uint32
	Rotate, Colorspace                   uint32
	Reserved                             [4]uint32
}

type fixInfo struct {
	ID                            [16]byte
	SmemStart                     uintptr // unsigned long
	SmemLen, Type, TypeAux        uint32
	Visual                        uint32
	XPanStep, YPanStep, YWrapStep uint16
	_                             uint16
	LineLength                    uint32
	MmioStart                     uintptr
	MmioLen, Accel                uint32
	Capabilities                  uint16
	Reserved                      [2]uint16
}

// Open maps framebuffer n, /dev/fbN, with geometry from
// /sys/class/graphics/fbN and the device's own ioctls.
func Open(n int) (*Framebuffer, error) {
	if n < 0 || n > 31 {
		return nil, fmt.Errorf("fb: no framebuffer %d", n)
	}
	return openAt(fmt.Sprintf("/dev/fb%d", n), fmt.Sprintf("/sys/class/graphics/fb%d", n), nil)
}

// openAt opens the device at dev with its sysfs directory sys. Tests pass
// a regular file and a fake directory, and force, which stands in for
// the ioctls a regular file can't answer.
func openAt(dev, sys string, force *Info) (*Framebuffer, error) {
	in, err := readSysfs(sys)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("fb: %w", err)
	}
	defer f.Close() // the mapping outlives the descriptor
	size := 0
	var vi varInfo
	var fi fixInfo
	ok, err := ioctls(f, &vi, &fi)
	switch {
	case err != nil:
		return nil, err
	case ok:
		if fi.Visual != visualTrueColor && fi.Visual != visualDirectColor {
			return nil, fmt.Errorf("fb: visual %d is not true colour", fi.Visual)
		}
		in.Width, in.Height = int(vi.XRes), int(vi.YRes)
		in.Stride = int(fi.LineLength)
		in.Format = Format{int(vi.BitsPerPixel), Field{vi.Red.Offset, vi.Red.Length}, Field{vi.Green.Offset, vi.Green.Length}, Field{vi.Blue.Offset, vi.Blue.Length}}
		in.Offset = int(vi.YOffset)*in.Stride + int(vi.XOffset)*int(vi.BitsPerPixel)/8
		size = int(fi.SmemLen)
	default:
		st, err := f.Stat()
		if err != nil {
			return nil, fmt.Errorf("fb: %w", err)
		}
		size = int(min(st.Size(), 1<<31))
	}
	if force != nil {
		in = *force
	}
	if err := in.check(size); err != nil {
		return nil, err
	}
	var mem []byte
	var merr error
	c, err := f.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("fb: %w", err)
	}
	if err := c.Control(func(fd uintptr) {
		mem, merr = syscall.Mmap(int(fd), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	}); err != nil {
		return nil, fmt.Errorf("fb: %w", err)
	}
	if merr != nil {
		return nil, fmt.Errorf("fb: mmap %s: %w", dev, merr)
	}
	return &Framebuffer{info: in, mem: mem, unmap: func() error { return syscall.Munmap(mem) }}, nil
}

// ioctls reads the variable and fixed screen info; false without error
// means f isn't a framebuffer that answers them (a regular file in tests).
func ioctls(f *os.File, vi *varInfo, fi *fixInfo) (bool, error) {
	c, err := f.SyscallConn()
	if err != nil {
		return false, fmt.Errorf("fb: %w", err)
	}
	var e1, e2 syscall.Errno
	if err := c.Control(func(fd uintptr) {
		_, _, e1 = syscall.Syscall(syscall.SYS_IOCTL, fd, fbiogetVScreenInfo, uintptr(unsafe.Pointer(vi)))
		if e1 == 0 {
			_, _, e2 = syscall.Syscall(syscall.SYS_IOCTL, fd, fbiogetFScreenInfo, uintptr(unsafe.Pointer(fi)))
		}
	}); err != nil {
		return false, fmt.Errorf("fb: %w", err)
	}
	for _, e := range []syscall.Errno{e1, e2} {
		switch {
		case e == 0:
		case errors.Is(e, syscall.ENOTTY), errors.Is(e, syscall.EINVAL):
			return false, nil
		default:
			return false, fmt.Errorf("fb: ioctl: %w", e)
		}
	}
	return true, nil
}
