// Package watch reports changed paths under a root: inotify, kqueue or
// ReadDirectoryChangesW where the OS has them, and a stat poll elsewhere.
package watch

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"time"

	"sumi/internal/root"
)

// Watcher sends root-relative slash paths that changed: created, written,
// removed or renamed. "." means "anything may have changed" (an overflowed
// queue or a lost watch), so the receiver should reload everything.
type Watcher interface {
	Events() <-chan string
	Close() error
}

// All is the event that stands for every path.
const All = "."

// PollEvery is the fallback poll period.
const PollEvery = time.Second

// New watches r with the OS's facility and falls back to polling, with a
// warning on warn, when that is missing or fails.
func New(r *root.Root, warn io.Writer) Watcher {
	w, err := native(r, warn)
	if err == nil {
		return w
	}
	fmt.Fprintf(warn, "sumi: watch: %v; polling every %v\n", err, PollEvery)
	return NewPoll(r, PollEvery, warn)
}

// skip names the trees no watcher descends into: version control churn
// and sumi's own trash.
func skip(rel string) bool {
	for p := rel; p != "." && p != "/" && p != ""; p = path.Dir(p) {
		switch path.Base(p) {
		case ".git", ".hg", ".svn", ".sumi-trash":
			return true
		}
	}
	return false
}

func join(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

// walk calls fn for rel and everything below it that skip allows, without
// following symlinks, until fn returns false.
func walk(r *root.Root, rel string, fn func(rel string, d fs.DirEntry) bool) bool {
	ents, err := r.ReadDir(rel)
	if err != nil {
		return true // vanished or unreadable: its parent's change covers it
	}
	for _, e := range ents {
		p := join(rel, e.Name())
		if skip(p) {
			continue
		}
		if !fn(p, e) {
			return false
		}
		if e.IsDir() && !walk(r, p, fn) {
			return false
		}
	}
	return true
}
