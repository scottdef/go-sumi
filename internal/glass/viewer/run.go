package viewer

import (
	"io"
	"path/filepath"
	"time"

	"sumi/internal/glass/layout"
	"sumi/internal/glass/screen"
	"sumi/internal/root"
	"sumi/internal/watch"
)

// Config is one glass run.
type Config struct {
	Dir   string // the root
	Start string // a root-relative path to open first; "" or "." is the root
	Fonts layout.Fonts
	Warn  io.Writer // watch's fallback warnings
	// Watch, if false, turns off reload on save (tests).
	Watch bool
}

// settle is how long a burst of saves may last before the page reloads:
// an editor's write, rename and chmod come as one change.
const settle = 80 * time.Millisecond

// Run shows cfg on scr until a quit key, a closed window or the end of
// the screen's events.
func Run(cfg Config, scr screen.Screen) error {
	r, err := root.Open(cfg.Dir)
	if err != nil {
		return err
	}
	defer r.Close()
	start := cfg.Start
	if start == "" {
		start = "."
	}
	w, h := scr.Size()
	v, err := New(r, cfg.Fonts, start, w, h)
	if err != nil {
		return err
	}
	return v.loop(r, cfg, scr)
}

func (v *Viewer) loop(r *root.Root, cfg Config, scr screen.Screen) error {
	var changes <-chan string
	if cfg.Watch {
		wt := watch.New(r, cfg.Warn)
		defer wt.Close()
		changes = wt.Events()
	}
	pending := map[string]bool{}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	titler, _ := scr.(interface{ SetTitle(string) })
	title := ""
	dirty := true
	for {
		if dirty {
			if err := v.Draw(scr); err != nil {
				return err
			}
			dirty = false
			if t := "sumi glass — " + v.Title(); titler != nil && t != title {
				titler.SetTitle(t)
				title = t
			}
		}
		select {
		case e, ok := <-scr.Events():
			if !ok {
				return nil
			}
			switch e.Kind {
			case screen.Quit:
				return nil
			case screen.KeyPress:
				if v.Key(e.Key) {
					return nil
				}
			case screen.Resize:
				v.Resize(e.W, e.H)
			case screen.Click:
				if e.Button == 1 && e.Y < v.viewH() {
					v.Click(e.X, e.Y)
				}
			case screen.Scroll:
				v.ScrollWheel(e.Y)
			}
			// Coalesce what is already queued (a held key, a drag-resize)
			// into one frame.
			dirty = true
		case p, ok := <-changes:
			if !ok {
				changes = nil
				continue
			}
			pending[p] = true
			timer.Reset(settle)
		case <-timer.C:
			for p := range pending {
				if v.Changed(p) {
					dirty = true
					clear(pending)
					break
				}
			}
			clear(pending)
		}
	}
}

// StartPath splits a command-line argument into the root and the page to
// open: a directory is the root itself; a file opens inside its directory,
// so its links and images resolve beside it.
func StartPath(arg string, isDir bool) (dir, start string) {
	if arg == "" {
		return ".", "."
	}
	if isDir {
		return arg, "."
	}
	dir, file := filepath.Split(arg)
	if dir == "" {
		dir = "."
	}
	return dir, filepath.ToSlash(file)
}
