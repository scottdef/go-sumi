package watch

import (
	"fmt"
	"io"
	"io/fs"
	"sort"
	"sync"
	"time"

	"sumi/internal/root"
)

// MaxPolled bounds the poll watcher's snapshot (about 80 bytes an entry), so
// a huge tree costs at most ~1.6 MiB; beyond it, deeper paths go unwatched.
const MaxPolled = 20000

type stamp struct {
	size, mtime int64
	mode        fs.FileMode
}

// Poll stats the whole tree every period and reports what differs.
type Poll struct {
	r      *root.Root
	out    chan string
	done   chan struct{}
	exited chan struct{}
	warn   io.Writer
	once   sync.Once
	full   bool
}

// NewPoll starts polling r. Create it inside the bubble that tests it: its
// ticker belongs to the clock it starts on.
func NewPoll(r *root.Root, every time.Duration, warn io.Writer) *Poll {
	p := &Poll{r: r, out: make(chan string, 64), done: make(chan struct{}), exited: make(chan struct{}), warn: warn}
	snap := p.scan()
	go p.loop(snap, every)
	return p
}

func (p *Poll) Events() <-chan string { return p.out }

func (p *Poll) Close() error {
	p.once.Do(func() { close(p.done) })
	<-p.exited
	return nil
}

func (p *Poll) loop(snap map[string]stamp, every time.Duration) {
	defer close(p.exited)
	defer close(p.out)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-t.C:
		}
		next := p.scan()
		var changed []string
		for k, v := range next {
			if old, ok := snap[k]; !ok || old != v {
				changed = append(changed, k)
			}
		}
		for k := range snap {
			if _, ok := next[k]; !ok {
				changed = append(changed, k)
			}
		}
		sort.Strings(changed) // deterministic order for tests and logs
		snap = next
		for _, c := range changed {
			select {
			case p.out <- c:
			case <-p.done:
				return
			}
		}
	}
}

func (p *Poll) scan() map[string]stamp {
	m := make(map[string]stamp)
	walk(p.r, ".", func(rel string, d fs.DirEntry) bool {
		if len(m) >= MaxPolled {
			if !p.full && p.warn != nil {
				fmt.Fprintf(p.warn, "sumi: watch: more than %d paths; polling only the first %d\n", MaxPolled, MaxPolled)
			}
			p.full = true
			return false
		}
		if info, err := d.Info(); err == nil {
			m[rel] = stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
		}
		return true
	})
	return m
}
