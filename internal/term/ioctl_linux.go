package term

import (
	"syscall"
	"unsafe"
)

const (
	reqGet = syscall.TCGETS
	reqSet = syscall.TCSETS
)

// ioctl is ioctl(2) by number: Linux keeps its system call ABI stable.
func ioctl(fd uintptr, req uint, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(req), uintptr(arg)); e != 0 {
		return e
	}
	return nil
}
