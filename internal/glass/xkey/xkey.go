// Package xkey turns X keysyms into glass keys, for the X11 and Wayland
// backends, which both name keys with them.
package xkey

import "sumi/internal/glass/screen"

// codes are the keysyms glass understands beyond characters
// (X11 keysymdef.h).
var codes = map[uint32]screen.Code{
	0xff08: screen.Backspace, 0xff09: screen.Tab, 0xff0d: screen.Enter, 0xff8d: screen.Enter,
	0xff1b: screen.Esc, 0xffff: screen.Delete, 0xff9f: screen.Delete,
	0xff50: screen.Home, 0xff95: screen.Home, 0xff57: screen.End, 0xff9c: screen.End,
	0xff51: screen.Left, 0xff96: screen.Left, 0xff52: screen.Up, 0xff97: screen.Up,
	0xff53: screen.Right, 0xff98: screen.Right, 0xff54: screen.Down, 0xff99: screen.Down,
	0xff55: screen.PgUp, 0xff9a: screen.PgUp, 0xff56: screen.PgDn, 0xff9b: screen.PgDn,
	0xfe20: screen.Backtab,
}

// Key is the key that sym, already chosen for the shift level, makes;
// shift and ctrl are the modifiers held. It is false for modifiers and
// keys glass ignores.
func Key(sym uint32, shift, ctrl bool) (screen.Key, bool) {
	if c, ok := codes[sym]; ok {
		if c == screen.Tab && shift {
			c = screen.Backtab
		}
		return screen.Key{Code: c}, true
	}
	r := Rune(sym)
	if r == 0 {
		return screen.Key{}, false
	}
	if ctrl {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if r >= 'a' && r <= 'z' {
			return screen.Key{Code: screen.Ctrl, R: r}, true
		}
	}
	return screen.Key{Code: screen.Rune, R: r}, true
}

// Rune is the character a keysym types, or 0.
func Rune(sym uint32) rune {
	switch {
	case sym >= 0x20 && sym <= 0x7e, sym >= 0xa0 && sym <= 0xff: // Latin-1
		return rune(sym)
	case sym >= 0x01000100 && sym <= 0x0110ffff: // Unicode keysyms
		return rune(sym - 0x01000000)
	case sym >= 0xffb0 && sym <= 0xffb9: // keypad digits
		return rune('0' + sym - 0xffb0)
	}
	switch sym {
	case 0xffaa:
		return '*'
	case 0xffab:
		return '+'
	case 0xffad:
		return '-'
	case 0xffae:
		return '.'
	case 0xffaf:
		return '/'
	case 0xff80: // keypad space
		return ' '
	}
	return 0
}
