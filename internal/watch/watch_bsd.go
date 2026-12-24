//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package watch

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sync"
	"syscall"

	"sumi/internal/root"
)

// MaxKqueue bounds the watched set: kqueue needs an open fd per watched
// file or directory. Directories come first (they reveal creates, deletes
// and the rename an editor's atomic save does); files fill what is left.
const MaxKqueue = 4096

const noteMask = syscall.NOTE_WRITE | syscall.NOTE_DELETE | syscall.NOTE_RENAME |
	syscall.NOTE_EXTEND | syscall.NOTE_ATTRIB | syscall.NOTE_LINK | syscall.NOTE_REVOKE

type knode struct {
	rel  string
	dir  bool
	f    *os.File // kept so the fd stays open (and is closed on Close)
	kids []string // a directory's entries at the last scan, sorted
}

type kqueue struct {
	r      *root.Root
	kq     int
	wake   [2]int // a pipe: Close writes to it to end the blocked Kevent
	nodes  map[int]*knode
	byRel  map[string]int
	budget int
	out    chan string
	exited chan struct{}
	warn   io.Writer
	once   sync.Once
	full   bool
}

// raiseNoFile lifts the soft fd limit toward the hard one (Go raises it at
// start-up too, but not past OPEN_MAX on macOS) and returns the soft limit.
func raiseNoFile() uint64 {
	var l syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &l) != nil {
		return 256
	}
	if l.Cur < l.Max {
		want := l
		want.Cur = min(l.Max, 2*MaxKqueue+256)
		if want.Cur > l.Cur && syscall.Setrlimit(syscall.RLIMIT_NOFILE, &want) == nil {
			l = want
		}
	}
	return uint64(l.Cur)
}

func native(r *root.Root, warn io.Writer) (Watcher, error) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, fmt.Errorf("kqueue: %w", err)
	}
	syscall.CloseOnExec(kq)
	w := &kqueue{r: r, kq: kq, nodes: map[int]*knode{}, byRel: map[string]int{},
		out: make(chan string, 256), exited: make(chan struct{}), warn: warn}
	if err := syscall.Pipe(w.wake[:]); err != nil {
		syscall.Close(kq)
		return nil, fmt.Errorf("kqueue: %w", err)
	}
	syscall.CloseOnExec(w.wake[0])
	syscall.CloseOnExec(w.wake[1])
	var ev [1]syscall.Kevent_t
	syscall.SetKevent(&ev[0], w.wake[0], syscall.EVFILT_READ, syscall.EV_ADD)
	if _, err := syscall.Kevent(kq, ev[:], nil, nil); err != nil {
		w.closeFDs()
		return nil, fmt.Errorf("kqueue: %w", err)
	}
	// Half the soft limit at most: the server needs fds for clients and files.
	w.budget = int(min(uint64(MaxKqueue), raiseNoFile()/2))
	if err := w.watch(".", true); err != nil {
		w.closeFDs()
		return nil, fmt.Errorf("kqueue: %w", err)
	}
	w.fill()
	go w.loop()
	return w, nil
}

func (w *kqueue) Events() <-chan string { return w.out }

func (w *kqueue) Close() error {
	w.once.Do(func() { syscall.Write(w.wake[1], []byte{0}) })
	<-w.exited
	return nil
}

func (w *kqueue) closeFDs() {
	for _, n := range w.nodes {
		n.f.Close()
	}
	syscall.Close(w.wake[0])
	syscall.Close(w.wake[1])
	syscall.Close(w.kq)
}

// watch opens rel through the root and registers it.
func (w *kqueue) watch(rel string, dir bool) error {
	if _, ok := w.byRel[rel]; ok {
		return nil
	}
	if len(w.nodes) >= w.budget {
		if !w.full {
			fmt.Fprintf(w.warn, "sumi: watch: kqueue budget of %d paths reached; %s and others are not watched\n", w.budget, rel)
		}
		w.full = true
		return nil
	}
	f, err := w.r.Open(rel)
	if err != nil {
		return err
	}
	fd := int(f.Fd())
	var ev [1]syscall.Kevent_t
	syscall.SetKevent(&ev[0], fd, syscall.EVFILT_VNODE, syscall.EV_ADD|syscall.EV_CLEAR)
	ev[0].Fflags = noteMask
	if _, err := syscall.Kevent(w.kq, ev[:], nil, nil); err != nil {
		f.Close()
		return err
	}
	n := &knode{rel: rel, dir: dir, f: f}
	if dir {
		n.kids = w.list(rel)
	}
	w.nodes[fd] = n
	w.byRel[rel] = fd
	return nil
}

func (w *kqueue) unwatch(rel string) {
	if fd, ok := w.byRel[rel]; ok {
		w.nodes[fd].f.Close() // closing the fd removes its kevent
		delete(w.nodes, fd)
		delete(w.byRel, rel)
	}
}

func (w *kqueue) list(rel string) []string {
	ents, err := w.r.ReadDir(rel)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

// fill spends the budget breadth-first: every directory, then files.
func (w *kqueue) fill() {
	var dirs, files []string
	walk(w.r, ".", func(p string, d fs.DirEntry) bool {
		switch {
		case d.IsDir():
			dirs = append(dirs, p)
		case d.Type().IsRegular():
			files = append(files, p)
		}
		return len(dirs)+len(files) < 4*MaxKqueue
	})
	depth := func(p string) int {
		n := 0
		for _, c := range p {
			if c == '/' {
				n++
			}
		}
		return n
	}
	slices.SortStableFunc(dirs, func(a, b string) int { return depth(a) - depth(b) })
	slices.SortStableFunc(files, func(a, b string) int { return depth(a) - depth(b) })
	for _, p := range dirs {
		w.watch(p, true)
	}
	for _, p := range files {
		w.watch(p, false)
	}
}

func (w *kqueue) loop() {
	defer close(w.exited)
	defer close(w.out)
	defer w.closeFDs()
	evs := make([]syscall.Kevent_t, 64)
	for {
		n, err := syscall.Kevent(w.kq, nil, evs, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return
		}
		for _, ev := range evs[:n] {
			fd := int(ev.Ident)
			if fd == w.wake[0] {
				return
			}
			node, ok := w.nodes[fd]
			if !ok {
				continue
			}
			w.handle(node, ev.Fflags)
		}
	}
}

func (w *kqueue) handle(n *knode, flags uint32) {
	gone := flags&(syscall.NOTE_DELETE|syscall.NOTE_RENAME|syscall.NOTE_REVOKE) != 0
	if n.rel == "." && gone {
		w.out <- All
		return
	}
	if !n.dir {
		w.out <- n.rel
		if gone { // an atomic save replaced the file: the directory's rescan watches the new one
			w.unwatch(n.rel)
		}
		return
	}
	if gone {
		w.unwatch(n.rel)
		w.out <- n.rel
		return
	}
	// A directory changed: diff its entries.
	now := w.list(n.rel)
	for _, name := range now {
		p := join(n.rel, name)
		_, watched := w.byRel[p]
		if skip(p) || (slices.Contains(n.kids, name) && watched) {
			continue
		}
		w.out <- p
		if info, err := w.r.Lstat(p); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			w.watch(p, info.IsDir())
		}
	}
	for _, name := range n.kids {
		if p := join(n.rel, name); !slices.Contains(now, name) && !skip(p) {
			w.out <- p
			w.unwatch(p)
		}
	}
	n.kids = now
}
