package tui

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWidth(t *testing.T) {
	for _, c := range []struct {
		s string
		w int
	}{{"abc", 3}, {"日本", 4}, {"e\u0301", 1}, {"😀", 2}, {"한글", 4}, {"ｱ", 1}, {"Ａ", 2}, {"\u200b", 0}} {
		if got := textWidth(c.s); got != c.w {
			t.Errorf("textWidth(%q) = %d, want %d", c.s, got, c.w)
		}
	}
	if got := clip("日本語", 5); got != "日本" {
		t.Errorf("clip = %q", got)
	}
}

func TestGridWide(t *testing.T) {
	g := newGrid(5, 1)
	g.Text(0, 0, "a日b", Style{}, 5)
	if s := g.String(); s != "a日b\n" {
		t.Fatalf("%q", s)
	}
	g.Set(2, 0, 'x', Style{}) // over the right half of 日
	if s := g.String(); s != "a xb\n" {
		t.Fatalf("overwriting a right half: %q", s)
	}
	g.Set(4, 0, '日', Style{}) // a wide rune can't hang off the edge
	if s := g.String(); s != "a xb\n" || g.At(4, 0).R != ' ' {
		t.Fatalf("wide at the edge: %q", s)
	}
	g.Set(0, 0, '\x1b', Style{})
	if g.At(0, 0).R != '\uFFFD' {
		t.Fatal("ESC reached the grid")
	}
}

// The second frame sends only what changed.
func TestFlushDiff(t *testing.T) {
	var out bytes.Buffer
	s := NewScreen(&out, 10, 2)
	s.Grid().Text(0, 0, "hello", Style{}, 10)
	s.Grid().Text(0, 1, "world", Style{A: Bold}, 10)
	s.Flush()
	first := out.String()
	if !strings.Contains(first, "\x1b[2J") || !strings.Contains(first, "hello") || !strings.Contains(first, "\x1b[0;1mworld") {
		t.Fatalf("first frame %q", first)
	}
	out.Reset()
	g := s.Grid()
	g.Text(0, 0, "hello", Style{}, 10)
	g.Text(0, 1, "word!", Style{A: Bold}, 10)
	s.Flush()
	if got, want := out.String(), "\x1b[?25l\x1b[2;4H\x1b[0;1md!\x1b[0m"; got != want {
		t.Fatalf("second frame %q, want %q", got, want)
	}
	out.Reset()
	s.CurOn, s.CurX, s.CurY = true, 3, 0
	s.Flush()
	if got, want := out.String(), "\x1b[?25l\x1b[1;4H\x1b[?25h"; got != want {
		t.Fatalf("unchanged frame %q, want %q", got, want)
	}
}

// FuzzDiff draws two frames and replays the bytes on a small VT emulator:
// the terminal must end up showing exactly the second frame.
func FuzzDiff(f *testing.F) {
	f.Add(uint8(8), uint8(3), []byte("hello world"), []byte("help\x00日本\x01x"))
	f.Add(uint8(3), uint8(2), []byte("日日日日"), []byte("a日b"))
	f.Fuzz(func(t *testing.T, w, h uint8, a, b []byte) {
		W, H := int(w%20)+1, int(h%6)+1
		var out bytes.Buffer
		s := NewScreen(&out, W, H)
		vt := newVT(W, H)
		for _, frame := range [][]byte{a, b} {
			g := s.Grid()
			g.Clear()
			paint(g, frame)
			want := *g
			want.c = append([]Cell(nil), g.c...)
			out.Reset()
			if err := s.Flush(); err != nil {
				t.Fatal(err)
			}
			vt.feed(t, out.Bytes())
			for i := range want.c {
				if want.c[i] != vt.c[i] {
					t.Fatalf("cell %d,%d: terminal %v, frame %v\nframe:\n%s\nbytes %q", i%W, i/W, vt.c[i], want.c[i], want.String(), out.Bytes())
				}
			}
		}
	})
}

// paint turns fuzz bytes into drawing: each pair is a style and a rune.
func paint(g *Grid, b []byte) {
	runes := []rune{'a', 'b', ' ', '日', 'é', 'x', '😀', 'z'}
	x, y := 0, 0
	for i := 0; i+1 < len(b); i += 2 {
		if b[i]&0x80 != 0 {
			x, y = int(b[i+1])%g.W, int(b[i+1]>>4)%g.H
			continue
		}
		st := Style{A: Attr(b[i] & 0x3f), FG: Color(b[i+1] >> 4 % 11)}
		g.Set(x, y, runes[b[i+1]%8], st)
		x++
		if x >= g.W {
			x, y = 0, (y+1)%g.H
		}
	}
}

// vt understands exactly what Screen sends: CUP, SGR, ED 2, cursor
// visibility, and printing with wide runes.
type vt struct {
	W, H int
	c    []Cell
	x, y int
	st   Style
}

func newVT(w, h int) *vt {
	v := &vt{W: w, H: h, c: make([]Cell, w*h)}
	for i := range v.c {
		v.c[i] = Cell{R: '?'} // garbage, until the first clear
	}
	return v
}

func (v *vt) feed(t *testing.T, b []byte) {
	for len(b) > 0 {
		if b[0] == 0x1b {
			if len(b) < 2 || b[1] != '[' {
				t.Fatalf("unexpected escape %q", b)
			}
			j := 2
			for j < len(b) && (b[j] < 0x40 || b[j] > 0x7e) {
				j++
			}
			if j == len(b) {
				t.Fatalf("unterminated CSI %q", b)
			}
			params, final := string(b[2:j]), b[j]
			b = b[j+1:]
			switch {
			case final == 'H':
				r, c := 1, 1 // CUP's defaults
				if p := strings.Split(params, ";"); len(p) == 2 {
					r, _ = strconv.Atoi(p[0])
					c, _ = strconv.Atoi(p[1])
				}
				v.x, v.y = c-1, r-1
			case final == 'J' && params == "2":
				for i := range v.c {
					v.c[i] = Cell{' ', v.st}
				}
			case final == 'm':
				v.st = Style{}
				for _, p := range strings.Split(params, ";") {
					n, _ := strconv.Atoi(p)
					switch {
					case n == 0:
						v.st = Style{}
					case n == 1:
						v.st.A |= Bold
					case n == 2:
						v.st.A |= Dim
					case n == 3:
						v.st.A |= Italic
					case n == 4:
						v.st.A |= Underline
					case n == 7:
						v.st.A |= Reverse
					case n == 9:
						v.st.A |= Strike
					case n >= 30 && n <= 37:
						v.st.FG = Color(n - 29)
					case n >= 90 && n <= 97:
						v.st.FG = Color(n - 81)
					case n >= 40 && n <= 47:
						v.st.BG = Color(n - 39)
					case n >= 100 && n <= 107:
						v.st.BG = Color(n - 91)
					}
				}
			case params == "?25" && (final == 'l' || final == 'h'):
			default:
				t.Fatalf("unexpected CSI %q%c", params, final)
			}
			continue
		}
		r, n := utf8.DecodeRune(b)
		b = b[n:]
		w := runeWidth(r)
		if v.x < 0 || v.y < 0 || v.x+w > v.W || v.y >= v.H {
			t.Fatalf("printing %q at %d,%d off a %dx%d screen", r, v.x, v.y, v.W, v.H)
		}
		v.c[v.y*v.W+v.x] = Cell{r, v.st}
		if w == 2 {
			v.c[v.y*v.W+v.x+1] = Cell{0, v.st}
		}
		v.x += w
	}
}
