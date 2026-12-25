package piece

import (
	"os"
	"syscall"
)

var pageSize = int64(os.Getpagesize())

// dropPages tells the kernel the whole pages inside b[off:off+n] aren't
// needed. For a read-only file mapping that only drops them from RSS; the
// next read faults them back in from the file.
func dropPages(b []byte, off, n int64) {
	start := (off + pageSize - 1) / pageSize * pageSize
	end := (off + n) / pageSize * pageSize
	if off+n == int64(len(b)) {
		end = off + n // the last, partial page too
	}
	if end > start {
		syscall.Madvise(b[start:end], syscall.MADV_DONTNEED)
	}
}
