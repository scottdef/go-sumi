// Package term puts the controlling terminal into raw mode and always gives
// it back: on return, on panic, and on a termination signal.
//
// Each OS is driven by its own system interface, with no child process:
// the termios and window-size ioctls on Linux, macOS and the BSDs
// (TCGETS/TCSETS or TIOCGETA/TIOCSETA, and TIOCGWINSZ); GetConsoleMode,
// SetConsoleMode and GetConsoleScreenBufferInfo on Windows; /dev/consctl on
// Plan 9. Other Unixes, whose syscall package has no ioctl, fall back to
// stty(1).
package term

import (
	"bytes"
	"errors"
	"os"
	"os/signal"
	"strconv"
	"sync"
)

// ErrNotTerminal is returned by Open when its input is not a terminal.
var ErrNotTerminal = errors.New("term: not a terminal")

// Size is a terminal's size in character cells.
type Size struct{ Cols, Rows int }

// maxDim bounds a size read from the terminal, so a hostile reply can't
// make a caller allocate a huge back buffer.
const maxDim = 10000

// Term is one terminal: in is where keys come from, out where frames go.
type Term struct {
	in, out *os.File

	mu    sync.Mutex // raw and saved; never held across a read
	raw   bool
	saved state

	pmu     sync.Mutex // pending; never held across a read either
	pending []byte     // input read past a size reply, returned by Read first

	resizeOnce sync.Once
	resize     chan Size
	quit       chan struct{}
	closeOnce  sync.Once
}

// Open checks that in is a terminal and returns it, not yet raw.
func Open(in, out *os.File) (*Term, error) {
	if !isTerminal(in) {
		return nil, ErrNotTerminal
	}
	return &Term{in: in, out: out, quit: make(chan struct{})}, nil
}

// Raw puts the terminal into raw mode: no echo, no line editing, no
// signals from the keyboard, no output processing. It saves the current
// mode first, so Restore puts back exactly what was there.
func (t *Term) Raw() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.raw {
		return nil
	}
	s, err := makeRaw(t)
	if err != nil {
		return err
	}
	t.saved, t.raw = s, true
	return nil
}

// Restore puts back the mode Raw saved. It is safe to call more than once
// and from any goroutine.
func (t *Term) Restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.raw {
		return nil
	}
	if err := restore(t, t.saved); err != nil {
		return err
	}
	t.raw = false
	return nil
}

// Size reports the terminal's size now.
func (t *Term) Size() (Size, error) { return size(t) }

// Resize returns a channel that receives the new size each time the
// terminal changes size. Only the latest size is kept if the reader falls
// behind. Unix sends on SIGWINCH and Windows polls the console window
// twice a second. Plan 9 sends nothing; callers re-read Size when the user
// asks for a redraw.
func (t *Term) Resize() <-chan Size {
	t.resizeOnce.Do(func() {
		t.resize = make(chan Size, 1)
		watchResize(t)
	})
	return t.resize
}

// sendSize offers s on the resize channel, replacing a size not yet read.
func (t *Term) sendSize(s Size) {
	for {
		select {
		case t.resize <- s:
			return
		default:
		}
		select {
		case <-t.resize:
		default:
		}
	}
}

// Read reads keys, first returning any input that arrived ahead of a size
// reply.
func (t *Term) Read(p []byte) (int, error) {
	t.pmu.Lock()
	if len(t.pending) > 0 {
		n := copy(p, t.pending)
		t.pending = t.pending[n:]
		t.pmu.Unlock()
		return n, nil
	}
	t.pmu.Unlock()
	return t.in.Read(p)
}

// Write writes to the terminal's output.
func (t *Term) Write(p []byte) (int, error) { return t.out.Write(p) }

// Close restores the terminal and stops watching for resizes. It does not
// close in or out, which belong to the caller.
func (t *Term) Close() error {
	t.closeOnce.Do(func() { close(t.quit) })
	return t.Restore()
}

// Rawer is what Run needs; *Term is one.
type Rawer interface {
	Raw() error
	Restore() error
}

// exit is os.Exit; tests replace it.
var exit = os.Exit

// Run puts r into raw mode, runs f, and restores r however f ends. On a
// panic it restores before the panic continues, so the trace prints on a
// sane terminal. On a termination signal it restores and exits with
// status 1, since in raw mode the keyboard sends no signals, and a signal
// therefore comes from outside.
func Run(r Rawer, f func() error) error {
	if err := r.Raw(); err != nil {
		return err
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, stopSignals...)
	done := make(chan struct{})
	go func() {
		select {
		case <-sigs:
			r.Restore()
			exit(1)
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(sigs)
		close(done)
		r.Restore()
	}()
	return f()
}

// SizeQuery asks a VT terminal for its size: save the cursor, move it as
// far down and right as it goes, ask where it is, and restore it.
const SizeQuery = "\x1b7\x1b[9999;9999H\x1b[6n\x1b8"

// parseCPR finds a cursor position report (ESC [ rows ; cols R) in b. It
// returns the size and b without the report, or ok false and b unchanged
// if no complete report is there. Keys typed before the reply arrived stay
// in rest. It never modifies b.
func parseCPR(b []byte) (s Size, rest []byte, ok bool) {
	for i := 0; ; {
		j := bytes.Index(b[i:], []byte("\x1b["))
		if j < 0 {
			return Size{}, b, false
		}
		start := i + j
		k := start + 2
		rows, k1, ok1 := digits(b, k)
		if ok1 && k1 < len(b) && b[k1] == ';' {
			cols, k2, ok2 := digits(b, k1+1)
			if ok2 && k2 < len(b) && b[k2] == 'R' {
				rest = append(append(make([]byte, 0, len(b)-(k2+1-start)), b[:start]...), b[k2+1:]...)
				return Size{Cols: cols, Rows: rows}, rest, true
			}
		}
		i = start + 1
	}
}

// digits parses a decimal in 1..maxDim at b[i:], returning it and the
// index just past it.
func digits(b []byte, i int) (int, int, bool) {
	j := i
	for j < len(b) && b[j] >= '0' && b[j] <= '9' && j-i < 6 {
		j++
	}
	if j == i || (j < len(b) && b[j] >= '0' && b[j] <= '9') {
		return 0, j, false
	}
	n, err := strconv.Atoi(string(b[i:j]))
	if err != nil || n < 1 || n > maxDim {
		return 0, j, false
	}
	return n, j, true
}

// querySize asks the terminal for its size over the VT protocol and reads
// the reply, keeping any keys that arrive with it for Read. The terminal
// must be raw, or the reply waits for Enter and echoes, and nothing else
// may Read meanwhile, or it could take the reply.
func querySize(t *Term) (Size, error) {
	if _, err := t.out.WriteString(SizeQuery); err != nil {
		return Size{}, err
	}
	t.pmu.Lock()
	buf := t.pending
	t.pending = nil
	t.pmu.Unlock()
	keep := func(b []byte) {
		t.pmu.Lock()
		t.pending = append(b, t.pending...)
		t.pmu.Unlock()
	}
	var tmp [64]byte
	for len(buf) < 4096 {
		n, err := t.in.Read(tmp[:])
		buf = append(buf, tmp[:n]...)
		if s, rest, ok := parseCPR(buf); ok {
			keep(rest)
			return s, nil
		}
		if err != nil {
			keep(buf)
			return Size{}, err
		}
	}
	keep(buf)
	return Size{}, errors.New("term: no reply to the size query")
}
