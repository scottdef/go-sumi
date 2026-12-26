package wayland

import (
	"errors"
	"strconv"
	"strings"

	"sumi/internal/glass/xkey"
)

// keymap maps an XKB keycode (an evdev code plus 8) to its keysyms at
// the first two shift levels of the first group.
type keymap map[uint32][2]uint32

// maxKeymap bounds the keymap a compositor may hand over; real ones are
// 40–80 KB.
const maxKeymap = 1 << 20

var errKeymap = errors.New("wayland: keymap")

// parseKeymap reads the parts of an XKB text keymap (xkb_v1, as
// libxkbcommon writes it) that glass needs: the keycodes section's names
// and the symbols section's first two levels. Types, compatibility and
// actions are ignored, so level choice is plain Shift, and Caps Lock
// for letters.
func parseKeymap(b []byte) (keymap, error) {
	if len(b) > maxKeymap {
		return nil, errKeymap
	}
	s := strings.TrimRight(string(b), "\x00")
	codes, ok := section(s, "xkb_keycodes")
	if !ok {
		return nil, errKeymap
	}
	syms, ok := section(s, "xkb_symbols")
	if !ok {
		return nil, errKeymap
	}
	names := map[string]uint32{}
	var aliases [][2]string
	for _, st := range strings.Split(codes, ";") {
		st = strings.TrimSpace(st)
		switch {
		case strings.HasPrefix(st, "<"):
			name, val, ok := strings.Cut(st, "=")
			n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 16)
			if ok && err == nil {
				names[strings.TrimSpace(name)] = uint32(n)
			}
		case strings.HasPrefix(st, "alias"):
			a, b, ok := strings.Cut(strings.TrimPrefix(st, "alias"), "=")
			if ok {
				aliases = append(aliases, [2]string{strings.TrimSpace(a), strings.TrimSpace(b)})
			}
		}
	}
	for _, al := range aliases {
		if n, ok := names[al[1]]; ok {
			if _, dup := names[al[0]]; !dup {
				names[al[0]] = n
			}
		}
	}
	km := keymap{}
	// Key bodies hold commas, never semicolons, so statements split on
	// those.
	for _, st := range strings.Split(syms, ";") {
		st = strings.TrimSpace(st)
		if !strings.HasPrefix(st, "key ") && !strings.HasPrefix(st, "key\t") {
			continue
		}
		open, end := strings.IndexByte(st, '{'), strings.LastIndexByte(st, '}')
		if open < 0 || end < open {
			continue
		}
		code, ok := names[strings.TrimSpace(st[4:open])]
		if !ok {
			continue
		}
		body := st[open+1 : end]
		if j := strings.Index(body, "symbols["); j >= 0 {
			body = body[j:]
			if k := strings.IndexByte(body, '='); k >= 0 {
				body = body[k+1:]
			}
		}
		l, r := strings.IndexByte(body, '['), strings.IndexByte(body, ']')
		if l < 0 || r < l {
			continue
		}
		var lv [2]uint32
		for n, f := range strings.SplitN(body[l+1:r], ",", 3) {
			if n == 2 {
				break
			}
			lv[n], _ = xkey.Lookup(strings.TrimSpace(f))
		}
		km[code] = lv
	}
	if len(km) == 0 {
		return nil, errKeymap
	}
	return km, nil
}

// section is the body of the block that keyword opens, braces balanced.
func section(s, keyword string) (string, bool) {
	i := strings.Index(s, keyword)
	if i < 0 {
		return "", false
	}
	s = s[i:]
	open := strings.IndexByte(s, '{')
	if open < 0 {
		return "", false
	}
	depth := 0
	for j := open; j < len(s); j++ {
		switch s[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[open+1 : j], true
			}
		}
	}
	return "", false
}

// usKeymap is the keymap glass falls back on when the compositor sends
// none it can read: US QWERTY by evdev code.
var usKeymap = func() keymap {
	km := keymap{}
	row := func(first uint32, lower, upper string) {
		u := []rune(upper)
		for i, r := range []rune(lower) {
			km[first+uint32(i)+8] = [2]uint32{uint32(r), uint32(u[i])}
		}
	}
	row(2, "1234567890-=", "!@#$%^&*()_+")
	row(16, "qwertyuiop[]", "QWERTYUIOP{}")
	row(30, "asdfghjkl;'`", "ASDFGHJKL:\"~")
	row(43, `\zxcvbnm,./`, "|ZXCVBNM<>?")
	for code, sym := range map[uint32]uint32{1: 0xff1b, 14: 0xff08, 28: 0xff0d, 57: ' ', 96: 0xff8d,
		102: 0xff50, 103: 0xff52, 104: 0xff55, 105: 0xff51, 106: 0xff53, 107: 0xff57, 108: 0xff54,
		109: 0xff56, 111: 0xffff} {
		km[code+8] = [2]uint32{sym, sym}
	}
	km[15+8] = [2]uint32{0xff09, 0xfe20}
	return km
}()
