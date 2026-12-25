package tui

import (
	"bytes"
	"unicode/utf8"
)

// KeyCode says what a Key is.
type KeyCode uint8

const (
	KRune KeyCode = iota // R is the character typed
	KCtrl                // R is the letter, 'a'..'z'
	KEnter
	KTab
	KBacktab
	KBackspace
	KDelete
	KEsc
	KUp
	KDown
	KLeft
	KRight
	KHome
	KEnd
	KPgUp
	KPgDn
	KSize // a cursor position report: the terminal's size is Size
)

// Key is one key press, or one terminal report.
type Key struct {
	Code KeyCode
	R    rune
	Size struct{ Cols, Rows int }
}

// ParseKeys is parseKeys for glass's framebuffer console, which reads
// the same terminal input.
func ParseKeys(b []byte, final bool) (keys []Key, rest []byte) { return parseKeys(b, final) }

// parseKeys turns terminal input into keys. A sequence cut off at the end
// of b comes back in rest, unless final is set: then a lone ESC is the
// Esc key and a partial sequence is dropped. Unknown sequences are
// skipped whole, so they never turn into typed text.
func parseKeys(b []byte, final bool) (keys []Key, rest []byte) {
	for len(b) > 0 {
		k, n := parseKey(b, final)
		if n == 0 {
			return keys, b
		}
		if k != nil {
			keys = append(keys, *k)
		}
		b = b[n:]
	}
	return keys, nil
}

// parseKey reads one key from b and how many bytes it took; 0 means b
// holds only the start of one. A nil key with n > 0 is input to skip.
func parseKey(b []byte, final bool) (*Key, int) {
	c := b[0]
	switch {
	case c == 0x1b:
		return parseEsc(b, final)
	case c == '\r' || c == '\n':
		if c == '\r' && len(b) > 1 && b[1] == '\n' {
			return &Key{Code: KEnter}, 2
		}
		return &Key{Code: KEnter}, 1
	case c == '\t':
		return &Key{Code: KTab}, 1
	case c == 0x7f || c == 0x08:
		return &Key{Code: KBackspace}, 1
	case c >= 1 && c <= 26:
		return &Key{Code: KCtrl, R: rune('a' + c - 1)}, 1
	case c < 0x20:
		return nil, 1
	}
	if !utf8.FullRune(b) && !final {
		return nil, 0
	}
	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError || r >= 0x80 && r < 0xa0 {
		return nil, n
	}
	return &Key{Code: KRune, R: r}, n
}

var csiTilde = map[string]KeyCode{
	"1": KHome, "7": KHome, "4": KEnd, "8": KEnd, "3": KDelete, "5": KPgUp, "6": KPgDn,
}

var csiLetter = map[byte]KeyCode{
	'A': KUp, 'B': KDown, 'C': KRight, 'D': KLeft, 'H': KHome, 'F': KEnd, 'Z': KBacktab,
}

func parseEsc(b []byte, final bool) (*Key, int) {
	if len(b) == 1 {
		if final {
			return &Key{Code: KEsc}, 1
		}
		return nil, 0
	}
	switch b[1] {
	case '[':
		return parseCSI(b, final)
	case 'O': // SS3: arrows and Home/End in application mode
		if len(b) < 3 {
			if final {
				return nil, len(b)
			}
			return nil, 0
		}
		if k, ok := csiLetter[b[2]]; ok {
			return &Key{Code: k}, 3
		}
		return nil, 3
	case 0x1b:
		return &Key{Code: KEsc}, 1
	}
	// Alt-something: sumi binds no Alt keys, so it is Esc then the key.
	return &Key{Code: KEsc}, 1
}

// parseCSI reads ESC [ params final.
func parseCSI(b []byte, final bool) (*Key, int) {
	j := 2
	for j < len(b) && b[j] >= 0x20 && b[j] < 0x40 {
		j++
	}
	if j == len(b) {
		if final || j > 32 {
			return nil, len(b)
		}
		return nil, 0
	}
	params, fin := b[2:j], b[j]
	n := j + 1
	if fin < 0x40 || fin > 0x7e { // not a CSI after all
		return &Key{Code: KEsc}, 1
	}
	if fin == 'R' { // a cursor position report, sent for a size query
		if s, _, ok := parseSizeReply(b[:n]); ok {
			k := &Key{Code: KSize}
			k.Size.Cols, k.Size.Rows = s[0], s[1]
			return k, n
		}
		return nil, n
	}
	if fin == '~' {
		p := params
		if i := bytes.IndexByte(p, ';'); i >= 0 { // a modifier: same key
			p = p[:i]
		}
		if k, ok := csiTilde[string(p)]; ok {
			return &Key{Code: k}, n
		}
		return nil, n
	}
	if k, ok := csiLetter[fin]; ok {
		return &Key{Code: k}, n
	}
	return nil, n
}

// parseSizeReply reads ESC [ rows ; cols R. Replies under 10×3 are taken
// for Shift-F3 and friends (ESC [ 1 ; 2 R), which share the form.
func parseSizeReply(b []byte) ([2]int, int, bool) {
	var v [2]int
	i, f := 2, 0
	for ; i < len(b) && b[i] != 'R'; i++ {
		switch c := b[i]; {
		case c >= '0' && c <= '9':
			v[f] = v[f]*10 + int(c-'0')
			if v[f] > 10000 {
				return v, 0, false
			}
		case c == ';' && f == 0:
			f = 1
		default:
			return v, 0, false
		}
	}
	rows, cols := v[0], v[1]
	if f != 1 || rows < 3 || cols < 10 {
		return v, 0, false
	}
	return [2]int{cols, rows}, i + 1, true
}
