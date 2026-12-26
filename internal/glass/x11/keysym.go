package x11

import (
	"sumi/internal/glass/screen"
	"sumi/internal/glass/xkey"
)

// Modifier bits in an event's state.
const (
	modShift   = 1 << 0
	modLock    = 1 << 1
	modControl = 1 << 2
)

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
	return xkey.Key(sym, state&modShift != 0, state&modControl != 0)
}
