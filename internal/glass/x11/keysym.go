package x11

import "sumi/internal/glass/screen"

// Modifier bits in an event's state.
const (
	modShift   = 1 << 0
	modLock    = 1 << 1
	modControl = 1 << 2
)

// Keysyms glass understands beyond characters (X11 keysymdef.h).
var keysyms = map[uint32]screen.Code{
	0xff08: screen.Backspace, 0xff09: screen.Tab, 0xff0d: screen.Enter, 0xff8d: screen.Enter,
	0xff1b: screen.Esc, 0xffff: screen.Delete, 0xff9f: screen.Delete,
	0xff50: screen.Home, 0xff95: screen.Home, 0xff57: screen.End, 0xff9c: screen.End,
	0xff51: screen.Left, 0xff96: screen.Left, 0xff52: screen.Up, 0xff97: screen.Up,
	0xff53: screen.Right, 0xff98: screen.Right, 0xff54: screen.Down, 0xff99: screen.Down,
	0xff55: screen.PgUp, 0xff9a: screen.PgUp, 0xff56: screen.PgDn, 0xff9b: screen.PgDn,
	0xfe20: screen.Backtab,
}

// key maps a keycode and modifier state to a key through the keyboard
// map (protocol §5: the second keysym is the shifted one).
func (win *Window) key(code uint8, state uint16) (screen.Key, bool) {
	i := int(code) - int(win.x.setup.minKey)
	if i < 0 || i >= len(win.keymap) {
		return screen.Key{}, false
	}
	syms := win.keymap[i]
	sym := uint32(0)
	if len(syms) > 0 {
		sym = syms[0]
	}
	if state&(modShift|modLock) != 0 && len(syms) > 1 && syms[1] != 0 {
		sym = syms[1]
	}
	if c, ok := keysyms[sym]; ok {
		if c == screen.Tab && state&modShift != 0 {
			c = screen.Backtab
		}
		return screen.Key{Code: c}, true
	}
	r := keysymRune(sym)
	if r == 0 {
		return screen.Key{}, false // a modifier, a function key
	}
	if state&modControl != 0 {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if r >= 'a' && r <= 'z' {
			return screen.Key{Code: screen.Ctrl, R: r}, true
		}
	}
	return screen.Key{Code: screen.Rune, R: r}, true
}

// keysymRune is the character a keysym types, or 0.
func keysymRune(sym uint32) rune {
	switch {
	case sym >= 0x20 && sym <= 0x7e, sym >= 0xa0 && sym <= 0xff: // Latin-1
		return rune(sym)
	case sym >= 0x01000100 && sym <= 0x0110ffff: // Unicode keysyms
		return rune(sym - 0x01000000)
	case sym >= 0xffb0 && sym <= 0xffb9: // keypad digits
		return rune('0' + sym - 0xffb0)
	case sym == 0xffaa, sym == 0xffab, sym == 0xffad, sym == 0xffae, sym == 0xffaf: // keypad * + - . /
		return map[uint32]rune{0xffaa: '*', 0xffab: '+', 0xffad: '-', 0xffae: '.', 0xffaf: '/'}[sym]
	case sym == 0xff80: // keypad space
		return ' '
	}
	return 0
}
