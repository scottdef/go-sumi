package xkey

import (
	"testing"

	"sumi/internal/glass/screen"
)

func TestRune(t *testing.T) {
	for sym, want := range map[uint32]rune{'a': 'a', 0xe9: 'é', 0x01000416: 'Ж', 0xffb7: '7', 0xffab: '+', 0xff80: ' ', 0xffe1: 0, 0xffbe: 0, 0x7f: 0} {
		if got := Rune(sym); got != want {
			t.Errorf("keysym %#x: %q, want %q", sym, got, want)
		}
	}
}

func TestKey(t *testing.T) {
	for _, c := range []struct {
		sym         uint32
		shift, ctrl bool
		want        screen.Key
		ok          bool
	}{
		{'j', false, false, screen.Key{Code: screen.Rune, R: 'j'}, true},
		{'L', true, true, screen.Key{Code: screen.Ctrl, R: 'l'}, true},
		{0xff09, true, false, screen.Key{Code: screen.Backtab}, true},
		{0xff56, false, false, screen.Key{Code: screen.PgDn}, true},
		{0xffe1, true, false, screen.Key{}, false}, // Shift_L
	} {
		got, ok := Key(c.sym, c.shift, c.ctrl)
		if got != c.want || ok != c.ok {
			t.Errorf("Key(%#x, %v, %v) = %v %v, want %v %v", c.sym, c.shift, c.ctrl, got, ok, c.want, c.ok)
		}
	}
}

func TestLookup(t *testing.T) {
	for name, want := range map[string]uint32{"a": 'a', "Z": 'Z', "space": ' ', "asciitilde": '~', "semicolon": ';', "0": '0',
		"eacute": 0xe9, "ydiaeresis": 0xff, "nobreakspace": 0xa0, "Page_Down": 0xff56, "ISO_Left_Tab": 0xfe20,
		"U20AC": 0x010020ac, "0x1000416": 0x01000416} {
		if got, ok := Lookup(name); !ok || got != want {
			t.Errorf("Lookup(%q) = %#x %v, want %#x", name, got, ok, want)
		}
	}
	for _, name := range []string{"Cyrillic_a", "dead_acute", "Uzz", "U7f", ""} {
		if _, ok := Lookup(name); ok {
			t.Errorf("Lookup(%q) is true", name)
		}
	}
	if len(ascii) != 0x7f-0x20 || len(latin1) != 0x100-0xa0 {
		t.Fatalf("tables: %d ascii, %d latin-1", len(ascii), len(latin1))
	}
}
