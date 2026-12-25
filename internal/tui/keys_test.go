package tui

import (
	"fmt"
	"strings"
	"testing"
)

func keyNames(ks []Key) string {
	var s []string
	for _, k := range ks {
		switch k.Code {
		case KRune:
			s = append(s, string(k.R))
		case KCtrl:
			s = append(s, "^"+string(k.R))
		case KSize:
			s = append(s, fmt.Sprintf("size%dx%d", k.Size.Cols, k.Size.Rows))
		default:
			s = append(s, [...]string{"", "", "Enter", "Tab", "Backtab", "BS", "Del", "Esc", "Up", "Down", "Left", "Right", "Home", "End", "PgUp", "PgDn"}[k.Code])
		}
	}
	return strings.Join(s, " ")
}

func TestParseKeys(t *testing.T) {
	for _, c := range []struct {
		in, want, rest string
		final          bool
	}{
		{"ab\r", "a b Enter", "", false},
		{"\x1b[A\x1b[B\x1b[C\x1b[D", "Up Down Right Left", "", false},
		{"\x1bOA\x1bOH\x1b[F", "Up Home End", "", false},
		{"\x1b[3~\x1b[5~\x1b[6~\x1b[1~\x1b[4~\x1b[7~\x1b[8~", "Del PgUp PgDn Home End Home End", "", false},
		{"\x1b[1;5A\x1b[3;2~", "Up Del", "", false}, // modifiers ignored
		{"\x13\x11\x7f\x08\t\x1b[Z", "^s ^q BS BS Tab Backtab", "", false},
		{"日本", "日 本", "", false},
		{"\x1b", "", "\x1b", false},
		{"\x1b", "Esc", "", true},
		{"a\x1b[", "a", "\x1b[", false},
		{"a\x1b[", "a", "", true},
		{"\xe6\x97", "", "\xe6\x97", false}, // half a rune: wait for the rest
		{"\xe6\x97", "", "", true},
		{"\x1b[24;80R", "size80x24", "", false},
		{"\x1b[1;2R", "", "", false}, // Shift-F3, not a size
		{"\x1b[?1;2c\x1b[200~x", "x", "", false},
		{"\x1bx", "Esc x", "", false},
		{"\x00\x1c\xc2\x85", "", "", false}, // controls are dropped
	} {
		keys, rest := parseKeys([]byte(c.in), c.final)
		if got := keyNames(keys); got != c.want || string(rest) != c.rest {
			t.Errorf("parseKeys(%q, %v) = %q rest %q; want %q rest %q", c.in, c.final, got, rest, c.want, c.rest)
		}
	}
}

func FuzzKeys(f *testing.F) {
	f.Add([]byte("\x1b[1;5A\x1b[24;80Rx\x1bO"))
	f.Fuzz(func(t *testing.T, b []byte) {
		keys, rest := parseKeys(b, false)
		if len(rest) > len(b) {
			t.Fatal("rest longer than input")
		}
		if len(rest) > 0 && len(rest) > 34 {
			t.Fatalf("held back %d bytes; a partial key is never that long", len(rest))
		}
		for _, k := range keys {
			if k.Code == KRune && (k.R < 0x20 || k.R == 0x7f) {
				t.Fatalf("control %q typed as text", k.R)
			}
		}
		keys2, rest2 := parseKeys(rest, true)
		if len(rest2) != 0 {
			t.Fatalf("final parse left %q", rest2)
		}
		_ = keys2
	})
}
