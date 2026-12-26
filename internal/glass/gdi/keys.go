// Package gdi opens a glass window on Windows: a Win32 window painted
// with GDI's SetDIBitsToDevice.
package gdi

import (
	"image"
	"unicode/utf16"

	"sumi/internal/glass/screen"
)

// Virtual-key codes glass reads from WM_KEYDOWN; the rest come as
// characters through WM_CHAR.
var vkCodes = map[uintptr]screen.Code{
	0x08: screen.Backspace, 0x09: screen.Tab, 0x0d: screen.Enter, 0x1b: screen.Esc,
	0x21: screen.PgUp, 0x22: screen.PgDn, 0x23: screen.End, 0x24: screen.Home,
	0x25: screen.Left, 0x26: screen.Up, 0x27: screen.Right, 0x28: screen.Down, 0x2e: screen.Delete,
}

// vkKey is the key a WM_KEYDOWN makes, if glass reads it there.
func vkKey(vk uintptr, shift bool) (screen.Key, bool) {
	c, ok := vkCodes[vk]
	if !ok {
		return screen.Key{}, false
	}
	if c == screen.Tab && shift {
		c = screen.Backtab
	}
	return screen.Key{Code: c}, true
}

// chars joins WM_CHAR's UTF-16 units into runes.
type chars struct{ high uint16 }

// key is the key one WM_CHAR unit completes. Backspace, Tab, Enter and
// Esc came already as WM_KEYDOWN, so their characters are dropped.
func (c *chars) key(u uint16) (screen.Key, bool) {
	r := rune(u)
	switch {
	case utf16.IsSurrogate(r) && u < 0xdc00:
		c.high = u
		return screen.Key{}, false
	case utf16.IsSurrogate(r):
		r = utf16.DecodeRune(rune(c.high), r)
		c.high = 0
		if r == 0xfffd {
			return screen.Key{}, false
		}
	}
	c.high = 0
	switch {
	case r == 0x08, r == 0x09, r == 0x0a, r == 0x0d, r == 0x1b, r == 0x7f:
		return screen.Key{}, false
	case r >= 1 && r <= 26: // Ctrl and a letter
		return screen.Key{Code: screen.Ctrl, R: 'a' + r - 1}, true
	case r < 0x20:
		return screen.Key{}, false
	}
	return screen.Key{Code: screen.Rune, R: r}, true
}

// wheel turns WM_MOUSEWHEEL deltas into notches: 120 to one, positive
// away from the user, which scrolls up.
type wheel struct{ acc int }

func (w *wheel) notches(delta int16) int {
	w.acc += int(delta)
	n := w.acc / 120
	w.acc -= n * 120
	return -n
}

// xy is a mouse message's position: two signed 16-bit halves.
func xy(lparam uintptr) (int, int) {
	return int(int16(lparam & 0xffff)), int(int16(lparam >> 16 & 0xffff))
}

// toBGRX writes RGBA pixels as a 32-bit DIB's B, G, R, unused.
func toBGRX(dst, src []byte) {
	for i := 0; i+3 < len(src) && i+3 < len(dst); i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0
	}
}

// stripPixels is strip's part r as a top-down BGRX DIB, in buf if it fits.
func stripPixels(buf []byte, strip *image.RGBA, r image.Rectangle) []byte {
	n := r.Dx() * r.Dy() * 4
	if cap(buf) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	row := r.Dx() * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		toBGRX(buf[(y-r.Min.Y)*row:][:row], strip.Pix[strip.PixOffset(r.Min.X, y):strip.PixOffset(r.Max.X, y)])
	}
	return buf
}
