package screen

import (
	"image"
	"io"
	"sync"
	"sync/atomic"
)

// Headless is a screen with no display: it takes frames and drops them,
// and reads keys from a terminal-like stream. glass's memory gates run on
// it, where there is no X server or console.
type Headless struct {
	w, h   int
	events chan Event
	stop   chan struct{}
	once   sync.Once
	Frames atomic.Int64 // frames flushed
	Pixels atomic.Int64 // pixels drawn
}

var _ Screen = (*Headless)(nil)

// NewHeadless returns a w×h headless screen with keys from keys.
func NewHeadless(w, h int, keys io.Reader) *Headless {
	s := &Headless{w: w, h: h, events: make(chan Event, 64), stop: make(chan struct{})}
	go TermKeys(keys, s.events, EscWait, s.stop)
	return s
}

func (s *Headless) Size() (int, int) { return s.w, s.h }
func (s *Headless) Draw(strip *image.RGBA) error {
	s.Pixels.Add(int64(strip.Rect.Intersect(image.Rect(0, 0, s.w, s.h)).Dx() * strip.Rect.Intersect(image.Rect(0, 0, s.w, s.h)).Dy()))
	return nil
}
func (s *Headless) Flush() error         { s.Frames.Add(1); return nil }
func (s *Headless) Events() <-chan Event { return s.events }
func (s *Headless) Close() error         { s.once.Do(func() { close(s.stop) }); return nil }
