package screen

import (
	"bytes"
	"io"
	"time"

	"sumi/internal/tui"
)

// EscWait is how long a lone ESC waits for the rest of a sequence before
// it counts as the Esc key, as in the TUI.
const EscWait = 25 * time.Millisecond

// TermKeys turns terminal input from r into key events on out, through
// the TUI's key parser, until r fails; then it closes out. Ctrl-L is an
// Expose of everything, since another console may have drawn over us.
// A send stops waiting when stop closes.
func TermKeys(r io.Reader, out chan<- Event, wait time.Duration, stop <-chan struct{}) {
	in := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				select {
				case in <- bytes.Clone(buf[:n]):
				case <-stop:
					return
				}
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
	send := func(keys []tui.Key) bool {
		for _, k := range keys {
			if e, ok := termEvent(k); ok {
				select {
				case out <- e:
				case <-stop:
					return false
				}
			}
		}
		return true
	}
	for {
		select {
		case b, ok := <-in:
			if !ok {
				return
			}
			var keys []tui.Key
			keys, pending = tui.ParseKeys(append(pending, b...), false)
			if !send(keys) {
				return
			}
			if len(pending) > 0 {
				esc.Reset(wait)
			}
		case <-esc.C:
			keys, _ := tui.ParseKeys(pending, true)
			pending = nil
			if !send(keys) {
				return
			}
		case <-stop:
			return
		}
	}
}

// Everything is the size an Expose uses for "redraw it all".
const Everything = 1 << 15

var termCodes = map[tui.KeyCode]Code{
	tui.KRune: Rune, tui.KCtrl: Ctrl, tui.KEnter: Enter, tui.KTab: Tab,
	tui.KBacktab: Backtab, tui.KBackspace: Backspace, tui.KDelete: Delete,
	tui.KEsc: Esc, tui.KUp: Up, tui.KDown: Down, tui.KLeft: Left,
	tui.KRight: Right, tui.KHome: Home, tui.KEnd: End, tui.KPgUp: PgUp, tui.KPgDn: PgDn,
}

func termEvent(k tui.Key) (Event, bool) {
	if k.Code == tui.KCtrl && k.R == 'l' {
		return Event{Kind: Expose, W: Everything, H: Everything}, true
	}
	c, ok := termCodes[k.Code]
	if !ok {
		return Event{}, false
	}
	return Event{Kind: KeyPress, Key: Key{Code: c, R: k.R}}, true
}
