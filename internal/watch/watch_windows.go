package watch

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"sumi/internal/root"
)

const notifyMask = syscall.FILE_NOTIFY_CHANGE_FILE_NAME | syscall.FILE_NOTIFY_CHANGE_DIR_NAME |
	syscall.FILE_NOTIFY_CHANGE_ATTRIBUTES | syscall.FILE_NOTIFY_CHANGE_SIZE |
	syscall.FILE_NOTIFY_CHANGE_LAST_WRITE | syscall.FILE_NOTIFY_CHANGE_CREATION

// rdc watches the whole tree with one handle on the root directory.
type rdc struct {
	h      syscall.Handle
	out    chan string
	exited chan struct{}
	closed atomic.Bool
	once   sync.Once
}

func native(r *root.Root, _ io.Writer) (Watcher, error) {
	p, err := syscall.UTF16PtrFromString(r.Dir())
	if err != nil {
		return nil, err
	}
	// Opening the root directory itself (no request path is involved), for
	// listing only; BACKUP_SEMANTICS is what lets CreateFile open a directory.
	h, err := syscall.CreateFile(p, syscall.FILE_LIST_DIRECTORY,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, fmt.Errorf("ReadDirectoryChanges: %w", err)
	}
	w := &rdc{h: h, out: make(chan string, 256), exited: make(chan struct{})}
	go w.loop()
	return w, nil
}

func (w *rdc) Events() <-chan string { return w.out }

// Close cancels the blocked call, retrying in case the loop was between
// calls when the first cancel landed.
func (w *rdc) Close() error {
	w.once.Do(func() {
		w.closed.Store(true)
		for {
			syscall.CancelIoEx(w.h, nil)
			select {
			case <-w.exited:
				syscall.CloseHandle(w.h)
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	<-w.exited
	return nil
}

func (w *rdc) loop() {
	defer close(w.exited)
	defer close(w.out)
	buf := make([]byte, 64<<10)
	for !w.closed.Load() {
		var n uint32
		if err := syscall.ReadDirectoryChanges(w.h, &buf[0], uint32(len(buf)), true, notifyMask, &n, nil, 0); err != nil {
			return
		}
		if n == 0 { // the kernel's buffer overflowed
			w.out <- All
			continue
		}
		for off := uint32(0); off+12 <= n; {
			next := binary.LittleEndian.Uint32(buf[off:])
			ln := binary.LittleEndian.Uint32(buf[off+8:])
			name := make([]uint16, 0, ln/2)
			for i := off + 12; i+1 < off+12+ln && i+1 < n; i += 2 {
				name = append(name, binary.LittleEndian.Uint16(buf[i:]))
			}
			if p := strings.ReplaceAll(string(utf16.Decode(name)), `\`, "/"); !skip(p) {
				w.out <- p
			}
			if next == 0 {
				break
			}
			off += next
		}
	}
}
