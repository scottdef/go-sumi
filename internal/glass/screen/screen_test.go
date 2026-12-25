package screen

import (
	"image"
	"io"
	"testing"
	"time"
)

// TestTermKeys: bytes become key events; a lone ESC waits, then counts.
func TestTermKeys(t *testing.T) {
	r, w := io.Pipe()
	out := make(chan Event, 16)
	go TermKeys(r, out, 20*time.Millisecond, make(chan struct{}))
	w.Write([]byte("q\x1b[A\x0c\x1b[6~"))
	want := []Event{
		{Kind: KeyPress, Key: Key{Code: Rune, R: 'q'}},
		{Kind: KeyPress, Key: Key{Code: Up}},
		{Kind: Expose, W: Everything, H: Everything},
		{Kind: KeyPress, Key: Key{Code: PgDn}},
	}
	for _, e := range want {
		if got := <-out; got != e {
			t.Errorf("event %+v, want %+v", got, e)
		}
	}
	w.Write([]byte("\x1b"))
	select {
	case got := <-out:
		if got.Kind != KeyPress || got.Key.Code != Esc {
			t.Errorf("lone ESC gave %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lone ESC never arrived")
	}
	w.Close()
	if _, ok := <-out; ok {
		t.Error("events not closed when input ended")
	}
}

// TestTermKeysStop: closing stop ends the reader even when nobody reads.
func TestTermKeysStop(t *testing.T) {
	r, w := io.Pipe()
	out := make(chan Event) // unbuffered, never read
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { TermKeys(r, out, time.Millisecond, stop); close(done) }()
	go w.Write([]byte("abc"))
	time.Sleep(20 * time.Millisecond)
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("TermKeys didn't stop")
	}
}

func TestHeadless(t *testing.T) {
	r, w := io.Pipe()
	s := NewHeadless(100, 50, r)
	if w, h := s.Size(); w != 100 || h != 50 {
		t.Errorf("size %d×%d", w, h)
	}
	s.Draw(image.NewRGBA(image.Rect(-10, 40, 200, 60)))
	s.Flush()
	if s.Frames.Load() != 1 || s.Pixels.Load() != 100*10 {
		t.Errorf("%d frames, %d pixels", s.Frames.Load(), s.Pixels.Load())
	}
	w.Write([]byte("j"))
	if e := <-s.Events(); e.Key.R != 'j' {
		t.Errorf("key %+v", e)
	}
	s.Close()
	w.Close()
}
