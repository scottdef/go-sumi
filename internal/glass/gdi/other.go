//go:build !windows

package gdi

import (
	"errors"
	"image"

	"sumi/internal/glass/screen"
)

// Window is a glass window on Windows; there are none on this system.
type Window struct{}

var _ screen.Screen = (*Window)(nil)

// Open fails: GDI is Windows'.
func Open(title string, w, h int) (*Window, error) { return nil, errors.New("gdi: not on this system") }

func (*Window) SetTitle(string)             {}
func (*Window) Size() (int, int)            { return 0, 0 }
func (*Window) Draw(*image.RGBA) error      { return nil }
func (*Window) Flush() error                { return nil }
func (*Window) Events() <-chan screen.Event { return nil }
func (*Window) Close() error                { return nil }
