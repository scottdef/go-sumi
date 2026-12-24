package watch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"syscall"

	"sumi/internal/root"
)

const inMask = syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE |
	syscall.IN_ATTRIB | syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_DELETE_SELF |
	syscall.IN_ONLYDIR | syscall.IN_DONT_FOLLOW | syscall.IN_EXCL_UNLINK

// inotify watches every directory of the tree (one watch each; the kernel's
// limit is fs.inotify.max_user_watches).
type inotify struct {
	r      *root.Root
	f      *os.File // non-blocking, so Close wakes the reader
	wds    map[int32]string
	out    chan string
	exited chan struct{}
	warn   io.Writer
	full   bool
	once   sync.Once
}

func native(r *root.Root, warn io.Writer) (Watcher, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("inotify: %w", err)
	}
	w := &inotify{r: r, f: os.NewFile(uintptr(fd), "inotify"), wds: map[int32]string{},
		out: make(chan string, 256), exited: make(chan struct{}), warn: warn}
	if err := w.add("."); err != nil {
		w.f.Close()
		return nil, fmt.Errorf("inotify: %w", err)
	}
	w.addTree(".", nil)
	go w.read()
	return w, nil
}

func (w *inotify) Events() <-chan string { return w.out }

func (w *inotify) Close() error {
	var err error
	w.once.Do(func() { err = w.f.Close() })
	<-w.exited
	return err
}

// add watches directory rel. Control keeps the fd open for the call, so a
// concurrent Close can never hand a reused fd number to the kernel.
func (w *inotify) add(rel string) error {
	if w.full {
		return nil
	}
	var wd int
	var err error
	c, _ := w.f.SyscallConn()
	if cerr := c.Control(func(fd uintptr) {
		wd, err = syscall.InotifyAddWatch(int(fd), w.r.Dir()+"/"+rel, inMask)
	}); cerr != nil {
		return cerr
	}
	if errors.Is(err, syscall.ENOSPC) {
		w.full = true
		fmt.Fprintf(w.warn, "sumi: watch: out of inotify watches (raise fs.inotify.max_user_watches); %s and later directories are not watched\n", rel)
		return nil
	}
	if err != nil {
		return err
	}
	w.wds[int32(wd)] = rel
	return nil
}

// addTree watches the directories below rel, and reports their files to
// found, if given (a directory moved in arrives with its contents).
func (w *inotify) addTree(rel string, found func(string)) {
	walk(w.r, rel, func(p string, d fs.DirEntry) bool {
		if d.IsDir() {
			w.add(p)
		}
		if found != nil {
			found(p)
		}
		return true
	})
}

func (w *inotify) dropTree(rel string) {
	c, _ := w.f.SyscallConn()
	for wd, p := range w.wds {
		if p == rel || strings.HasPrefix(p, rel+"/") {
			c.Control(func(fd uintptr) { syscall.InotifyRmWatch(int(fd), uint32(wd)) })
			delete(w.wds, wd)
		}
	}
}

func (w *inotify) read() {
	defer close(w.exited)
	defer close(w.out)
	buf := make([]byte, 16<<10)
	for {
		n, err := w.f.Read(buf)
		if err != nil {
			return // closed
		}
		for off := 0; off+syscall.SizeofInotifyEvent <= n; {
			wd := int32(binary.NativeEndian.Uint32(buf[off:]))
			mask := binary.NativeEndian.Uint32(buf[off+4:])
			ln := int(binary.NativeEndian.Uint32(buf[off+12:]))
			name := strings.TrimRight(string(buf[off+syscall.SizeofInotifyEvent:min(n, off+syscall.SizeofInotifyEvent+ln)]), "\x00")
			off += syscall.SizeofInotifyEvent + ln
			w.handle(wd, mask, name)
		}
	}
}

func (w *inotify) handle(wd int32, mask uint32, name string) {
	if mask&syscall.IN_Q_OVERFLOW != 0 {
		w.out <- All
		return
	}
	dir, ok := w.wds[wd]
	if mask&syscall.IN_IGNORED != 0 {
		delete(w.wds, wd)
		return
	}
	if !ok {
		return
	}
	if name == "" { // the directory itself
		if mask&syscall.IN_DELETE_SELF != 0 && dir == "." {
			w.out <- All
		}
		return
	}
	p := join(dir, name)
	if skip(p) {
		return
	}
	isDir := mask&syscall.IN_ISDIR != 0
	switch {
	case isDir && mask&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0:
		w.add(p)
		w.addTree(p, func(q string) { w.out <- q })
	case isDir && mask&syscall.IN_MOVED_FROM != 0:
		w.dropTree(p) // a move within the tree re-adds it under the new name
	case isDir && mask&syscall.IN_ATTRIB != 0:
		return
	}
	w.out <- p
}
