package fb

import (
	"image"
	"io"
	"os"
	"sync"

	"sumi/internal/glass/screen"
	"sumi/internal/term"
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
	stop   chan struct{}
	once   sync.Once
}

var _ screen.Screen = (*Console)(nil)

func (c *Console) Size() (int, int)             { return c.fb.Size() }
func (c *Console) Draw(strip *image.RGBA) error { return c.fb.Draw(strip) }
func (c *Console) Flush() error                 { return nil }
func (c *Console) Events() <-chan screen.Event  { return c.events }
func (c *Console) Close() error {
	var err error
	c.once.Do(func() { close(c.stop); err = c.fb.Close() })
	return err
}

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
		c := &Console{fb: fbuf, events: make(chan screen.Event, 64), stop: make(chan struct{})}
		defer c.Close()
		go screen.TermKeys(t, c.events, screen.EscWait, c.stop)
		return f(c)
	})
}
