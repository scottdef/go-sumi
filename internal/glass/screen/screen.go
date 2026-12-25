// Package screen is what glass draws on and hears from: a Linux
// framebuffer console or an X11 window.
package screen

import "image"

// Screen is one display. Draw takes strips, so a frame never needs to be
// in memory whole.
type Screen interface {
	// Size is the drawable area in pixels.
	Size() (w, h int)
	// Draw puts strip, whose bounds are in screen pixels, on the screen.
	Draw(strip *image.RGBA) error
	// Flush ends a frame.
	Flush() error
	// Events delivers input; it closes when the screen goes away.
	Events() <-chan Event
	Close() error
}

// Kind says what an Event is.
type Kind uint8

const (
	KeyPress Kind = iota
	Resize        // W and H are the new size; redraw everything
	Expose        // a part needs redrawing: the rectangle X, Y, W, H
	Click         // button Button at X, Y
	Scroll        // the wheel: Y is +1 down, −1 up
	Quit          // the window was closed
)

// Event is one input event.
type Event struct {
	Kind       Kind
	Key        Key
	X, Y, W, H int
	Button     int
}

// Code says which key a Key is.
type Code uint8

const (
	Rune Code = iota // R is the character typed
	Ctrl             // R is the letter, 'a'..'z'
	Enter
	Tab
	Backtab
	Backspace
	Delete
	Esc
	Up
	Down
	Left
	Right
	Home
	End
	PgUp
	PgDn
)

// Key is one key press.
type Key struct {
	Code Code
	R    rune
}
