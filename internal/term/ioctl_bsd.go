//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package term

import (
	"syscall"
	"unsafe"
)

const (
	reqGet = syscall.TIOCGETA
	reqSet = syscall.TIOCSETA
)

// sysIoctlPtr is the syscall package's own ioctl, which goes through libc
// where the system requires it (macOS, and OpenBSD 7.5 and later refuse
// raw system calls). syscall marks it for linkname in linkname_bsd.go.
//
//go:linkname sysIoctlPtr syscall.ioctlPtr
func sysIoctlPtr(fd int, req uint, arg unsafe.Pointer) error

func ioctl(fd uintptr, req uint, arg unsafe.Pointer) error {
	return sysIoctlPtr(int(fd), req, arg)
}
