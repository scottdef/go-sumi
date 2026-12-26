package shm

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// memfdNumber is memfd_create's system call number; package syscall is
// frozen and lacks it on most architectures.
func memfdNumber() uintptr {
	switch runtime.GOARCH {
	case "amd64":
		return 319
	case "386":
		return 356
	case "arm":
		return 385
	case "arm64", "riscv64", "loong64":
		return 279
	case "ppc64", "ppc64le":
		return 360
	case "s390x":
		return 350
	case "mips", "mipsle":
		return 4354
	case "mips64", "mips64le":
		return 5314
	}
	return 0
}

const mfdCloexec = 1

// anon is a memfd, which never has a name in any directory, or a
// removed temp file where the kernel is older than 3.17.
func anon() (*os.File, error) {
	if nr := memfdNumber(); nr != 0 {
		name := [...]byte{'s', 'u', 'm', 'i', 0}
		// unsafe: the system call takes the name's address; the array
		// stays alive across the call (the uintptr conversion is in the
		// call expression, as unsafe.Pointer rule 4 requires).
		fd, _, errno := syscall.Syscall(nr, uintptr(unsafe.Pointer(&name[0])), mfdCloexec, 0)
		if errno == 0 {
			return os.NewFile(fd, "memfd:sumi"), nil
		}
		if errno != syscall.ENOSYS {
			return nil, errno
		}
	}
	return tempAnon()
}
