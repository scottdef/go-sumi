package tui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
	"time"

	"sumi/internal/autosave"
	"sumi/internal/root"
	"sumi/internal/term"
)

// Config is what Run needs.
type Config struct {
	Dir      string
	RO       bool
	Autosave bool // save on a pause in typing, retrying while saves fail (autosave.Default)
	In, Out  *os.File
}

// escWait is how long a lone ESC waits for the rest of a sequence before
// it counts as the Esc key.
const escWait = 25 * time.Millisecond

// Run is sumi tui: it takes over the terminal until the user quits, and
// gives it back as it found it however Run ends.
func Run(cfg Config) error {
	r, err := root.Open(cfg.Dir)
	if err != nil {
		return err
	}
	defer r.Close()
	t, err := term.Open(cfg.In, cfg.Out)
	if errors.Is(err, term.ErrNotTerminal) {
		return errors.New("tui: needs a terminal on stdin and stdout")
	}
	if err != nil {
		return err
	}
	defer t.Close()
	return term.Run(t, func() error { return loop(t, r, cfg) })
}

// errStopped answers a save asked for as the face shuts down.
var errStopped = errors.New("tui: stopped")

func loop(t *term.Term, r *root.Root, cfg Config) error {
	// The alternate screen keeps the shell's scrollback as it was; the
	// deferred leave also runs on a panic, before term.Run restores.
	io.WriteString(t, "\x1b[?1049h")
	defer io.WriteString(t, "\x1b[0m\x1b[?25h\x1b[?1049l")
	sz, err := t.Size()
	if err != nil {
		sz = term.Size{Cols: 80, Rows: 24}
	}
	app := New(r, cfg.RO, sz.Cols, sz.Rows)
	defer app.Close()
	scr := NewScreen(t, sz.Cols, sz.Rows)

	// Autosave's policy runs on its own goroutine, but the buffer belongs
	// to this one: a save is a request that this loop answers at once.
	var (
		edits   chan struct{}
		saves   chan chan error
		notes   chan autosave.Event
		lastVer = app.Edits()
	)
	if cfg.Autosave && !cfg.RO {
		app.SetAutosave(true)
		edits, saves, notes = make(chan struct{}, 1), make(chan chan error), make(chan autosave.Event)
		stop, done := make(chan struct{}), make(chan struct{})
		defer func() { close(stop); <-done }() // before app.Close
		go func() {
			defer close(done)
			autosave.Default.Run(edits, stop, func() error {
				reply := make(chan error, 1)
				select {
				case saves <- reply:
					return <-reply
				case <-stop:
					return errStopped
				}
			}, func(e autosave.Event) {
				select {
				case notes <- e:
				case <-stop:
				}
			})
		}()
	}
	edited := func() {
		if v := app.Edits(); v != lastVer {
			lastVer = v
			if edits != nil && app.Dirty() {
				select {
				case edits <- struct{}{}:
				default: // one pending edit says as much as many
				}
			}
		}
	}

	in := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := t.Read(buf)
			if n > 0 {
				in <- bytes.Clone(buf[:n])
			}
			if err != nil {
				close(in)
				return
			}
		}
	}()
	resize := t.Resize()
	var poll <-chan time.Time
	if runtime.GOOS == "windows" { // no resize signal: ask for the size now and then
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		poll = tk.C
	}
	esc := time.NewTimer(escWait)
	esc.Stop()
	var pending []byte

	setSize := func(cols, rows int) {
		if cols != app.W || rows != app.H {
			app.Resize(cols, rows)
			scr.Resize(cols, rows)
		}
	}
	handle := func(keys []Key) {
		for _, k := range keys {
			switch {
			case k.Code == KSize:
				setSize(k.Size.Cols, k.Size.Rows)
			case k.Code == KCtrl && k.R == 'l':
				scr.Redraw()
				if runtime.GOOS == "windows" {
					io.WriteString(t, term.SizeQuery)
				} else if s, err := t.Size(); err == nil {
					setSize(s.Cols, s.Rows)
				}
			default:
				app.Key(k)
			}
		}
	}
	for !app.Quit() {
		x, y, on := app.Draw(scr.Grid())
		scr.CurX, scr.CurY, scr.CurOn = x, y, on
		if err := scr.Flush(); err != nil {
			return err
		}
		select {
		case b, ok := <-in:
			if !ok {
				return nil // the terminal went away
			}
			for more := true; more; { // take everything already typed before drawing
				var keys []Key
				keys, pending = parseKeys(append(pending, b...), false)
				handle(keys)
				select {
				case b, more = <-in:
				default:
					more = false
				}
			}
			if len(pending) > 0 {
				esc.Reset(escWait)
			}
			edited()
		case <-esc.C:
			keys, _ := parseKeys(pending, true)
			pending = nil
			handle(keys)
			edited()
		case reply := <-saves:
			reply <- app.AutoSave()
		case e := <-notes:
			app.AutoNote(e)
		case s := <-resize:
			setSize(s.Cols, s.Rows)
		case <-poll:
			io.WriteString(t, term.SizeQuery)
		}
	}
	return nil
}
