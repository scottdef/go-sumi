package fb

import (
	"bytes"
	"image"
	"io"
	"os"
	"sync"
	"time"

	"sumi/internal/glass/screen"
	"sumi/internal/term"
	"sumi/internal/tui"
)

// The console's cursor would blink over the picture: it is hidden while
// glass runs.
const (
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
)

// Console is a framebuffer with keys from the terminal it runs on.
type Console struct {
	fb     *Framebuffer
	events chan screen.Event
	once   sync.Once
}

var _ screen.Screen = (*Console)(nil)

func (c *Console) Size() (int, int)             { return c.fb.Size() }
func (c *Console) Draw(strip *image.RGBA) error { return c.fb.Draw(strip) }
func (c *Console) Flush() error                 { return nil }
func (c *Console) Events() <-chan screen.Event  { return c.events }
func (c *Console) Close() error                 { var err error; c.once.Do(func() { err = c.fb.Close() }); return err }

// Run opens framebuffer n and the terminal on stdin and stdout, puts the
// terminal in raw mode with its cursor hidden, and runs f. Whatever way
// f ends, the cursor and the terminal mode come back.
func Run(n int, f func(screen.Screen) error) error {
	fbuf, err := Open(n)
	if err != nil {
		return err
	}
	defer fbuf.Close()
	t, err := term.Open(os.Stdin, os.Stdout)
	if err != nil {
		return err
	}
	defer t.Close()
	return term.Run(t, func() error {
		io.WriteString(t, hideCursor)
		defer io.WriteString(t, showCursor)
		c := &Console{fb: fbuf, events: make(chan screen.Event, 64)}
		defer c.Close()
		go readKeys(t, c.events, escWait)
		return f(c)
	})
}

// escWait is how long a lone ESC waits for the rest of a sequence, as
// in the TUI.
const escWait = 25 * time.Millisecond

// readKeys turns terminal input into key events until r fails, then
// closes out.
func readKeys(r io.Reader, out chan<- screen.Event, wait time.Duration) {
	in := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				in <- bytes.Clone(buf[:n])
			}
			if err != nil {
				close(in)
				return
			}
		}
	}()
	defer close(out)
	esc := time.NewTimer(wait)
	esc.Stop()
	var pending []byte
	send := func(keys []tui.Key) {
		for _, k := range keys {
			if e, ok := event(k); ok {
				out <- e
			}
		}
	}
	for {
		select {
		case b, ok := <-in:
			if !ok {
				return
			}
			var keys []tui.Key
			keys, pending = tui.ParseKeys(append(pending, b...), false)
			send(keys)
			if len(pending) > 0 {
				esc.Reset(wait)
			}
		case <-esc.C:
			keys, _ := tui.ParseKeys(pending, true)
			pending = nil
			send(keys)
		}
	}
}

var codes = map[tui.KeyCode]screen.Code{
	tui.KRune: screen.Rune, tui.KCtrl: screen.Ctrl, tui.KEnter: screen.Enter, tui.KTab: screen.Tab,
	tui.KBacktab: screen.Backtab, tui.KBackspace: screen.Backspace, tui.KDelete: screen.Delete,
	tui.KEsc: screen.Esc, tui.KUp: screen.Up, tui.KDown: screen.Down, tui.KLeft: screen.Left,
	tui.KRight: screen.Right, tui.KHome: screen.Home, tui.KEnd: screen.End, tui.KPgUp: screen.PgUp, tui.KPgDn: screen.PgDn,
}

// event maps a terminal key to a screen event. Ctrl-L asks for a full
// redraw, since another console may have drawn over the framebuffer.
func event(k tui.Key) (screen.Event, bool) {
	if k.Code == tui.KCtrl && k.R == 'l' {
		return screen.Event{Kind: screen.Expose, W: MaxSide, H: MaxSide}, true
	}
	c, ok := codes[k.Code]
	if !ok {
		return screen.Event{}, false
	}
	return screen.Event{Kind: screen.KeyPress, Key: screen.Key{Code: c, R: k.R}}, true
}
