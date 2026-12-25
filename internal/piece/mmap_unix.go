//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package piece

import (
	"fmt"
	"io"
	"math"
	"os"
	"runtime/debug"
	"sync"
	"syscall"
)

// mapped reports whether this OS maps originals.
const mapped = true

// region is a read-only shared mapping of the original. syscall.Mmap
// hands back a []byte, so this needs no unsafe.
type region struct {
	mu sync.RWMutex // Close waits for reads; a read never blocks on anything
	b  []byte
}

// Map makes an Original of f, taking ownership of it. A regular file is
// mapped read-only and f closed at once (the mapping outlives the fd);
// sumi's own saves rename a new file over the old one, so the mapped
// inode never changes under the buffer.
func Map(f *os.File) (Original, error) {
	o, err := openFile(f)
	if err != nil {
		return nil, err
	}
	size := o.Len()
	if size == 0 || size > math.MaxInt {
		return o, nil // nothing to map, or too big for this address space
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return o, nil // a file system that can't map: read it instead
	}
	f.Close()
	return &region{b: b}, nil
}

func (m *region) Len() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return int64(len(m.b))
}

// ReadAt copies from the mapping. If another program truncated the file,
// touching the missing pages faults; SetPanicOnFault turns that into a
// panic this recovers as ErrChanged, instead of a SIGBUS that kills sumi.
func (m *region) ReadAt(p []byte, off int64) (n int, err error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if off < 0 || m.b == nil {
		return 0, os.ErrClosed
	}
	if off >= int64(len(m.b)) {
		return 0, io.EOF
	}
	defer func() {
		if recover() != nil {
			n, err = 0, ErrChanged
		}
	}()
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	n = copy(p, m.b[off:])
	if n < len(p) {
		err = io.EOF
	}
	return n, err
}

func (m *region) drop(off, n int64) { dropPages(m.b, off, n) }

func (m *region) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.b == nil {
		return nil
	}
	err := syscall.Munmap(m.b)
	m.b = nil
	if err != nil {
		return fmt.Errorf("piece: munmap: %w", err)
	}
	return nil
}
