package gdi

import (
	"image"
	"image/color"
	"testing"

	"sumi/internal/glass/screen"
)

func TestVKKey(t *testing.T) {
	if k, ok := vkKey(0x22, false); !ok || k.Code != screen.PgDn {
		t.Errorf("PgDn: %v %v", k, ok)
	}
	if k, _ := vkKey(0x09, true); k.Code != screen.Backtab {
		t.Errorf("shift-Tab: %v", k)
	}
	if _, ok := vkKey('J', false); ok {
		t.Error("a letter's key made a key; it comes as WM_CHAR")
	}
}

func TestChars(t *testing.T) {
	var c chars
	for _, tc := range []struct {
		units []uint16
		want  screen.Key
		ok    bool
	}{
		{[]uint16{'j'}, screen.Key{Code: screen.Rune, R: 'j'}, true},
		{[]uint16{0xe9}, screen.Key{Code: screen.Rune, R: 'é'}, true},
		{[]uint16{4}, screen.Key{Code: screen.Ctrl, R: 'd'}, true},
		{[]uint16{0x0d}, screen.Key{}, false},
		{[]uint16{0x09}, screen.Key{}, false},
		{[]uint16{0xd83d, 0xde00}, screen.Key{Code: screen.Rune, R: '😀'}, true},
		{[]uint16{0xde00}, screen.Key{}, false}, // a lone low surrogate
	} {
		var k screen.Key
		var ok bool
		for _, u := range tc.units {
			k, ok = c.key(u)
		}
		if k != tc.want || ok != tc.ok {
			t.Errorf("%x: %v %v, want %v %v", tc.units, k, ok, tc.want, tc.ok)
		}
	}
}

func TestWheel(t *testing.T) {
	var w wheel
	if n := w.notches(120); n != -1 {
		t.Errorf("a notch away: %d", n)
	}
	if n := w.notches(-60); n != 0 {
		t.Errorf("half a notch: %d", n)
	}
	if n := w.notches(-60); n != 1 {
		t.Errorf("the other half: %d", n)
	}
	if n := w.notches(-360); n != 3 {
		t.Errorf("three: %d", n)
	}
}

func TestXY(t *testing.T) {
	if x, y := xy(uintptr(0xfffe0010)); x != 16 || y != -2 {
		t.Errorf("%d,%d", x, y)
	}
}

func TestStripPixels(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 32, 10, 64))
	m.SetRGBA(3, 40, color.RGBA{1, 2, 3, 255})
	b := stripPixels(nil, m, image.Rect(2, 40, 6, 41))
	if len(b) != 16 || b[4] != 3 || b[5] != 2 || b[6] != 1 || b[7] != 0 {
		t.Errorf("%v", b)
	}
}
