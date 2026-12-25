package tui

import (
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Attr is a set of text attributes.
type Attr uint8

const (
	Bold Attr = 1 << iota
	Dim
	Italic
	Underline
	Reverse
	Strike
)

// Color is one of the 16 ANSI colors plus one, or 0 for the terminal's
// default. The 16 are the ones every terminal has and the user themed.
type Color uint8

const (
	Default Color = iota
	Black
	Red
	Green
	Yellow
	Blue
	Magenta
	Cyan
	White
	Gray // bright black
)

// Style is how a cell looks.
type Style struct {
	A      Attr
	FG, BG Color
}

// Cell is one character cell. A wide rune fills two: the second holds
// R == 0.
type Cell struct {
	R rune
	S Style
}

var blank = Cell{R: ' '}

// Grid is a frame of cells.
type Grid struct {
	W, H int
	c    []Cell
}

func newGrid(w, h int) Grid {
	g := Grid{W: max(w, 0), H: max(h, 0)}
	g.c = make([]Cell, g.W*g.H)
	g.Clear()
	return g
}

// Clear blanks the whole grid.
func (g *Grid) Clear() {
	for i := range g.c {
		g.c[i] = blank
	}
}

// At is the cell at x, y.
func (g *Grid) At(x, y int) Cell { return g.c[y*g.W+x] }

// Set puts r at x, y, keeping wide runes whole: a wide rune that would
// hang off the right edge becomes a space, and overwriting half of a wide
// rune blanks its other half.
func (g *Grid) Set(x, y int, r rune, s Style) {
	if x < 0 || y < 0 || x >= g.W || y >= g.H {
		return
	}
	r = printable(r)
	w := runeWidth(r)
	if w == 0 {
		return // combining marks are dropped rather than mis-measured
	}
	if w == 2 && x == g.W-1 {
		r, w = ' ', 1
	}
	row := g.c[y*g.W : (y+1)*g.W]
	if row[x].R == 0 && x > 0 { // the right half of a wide rune
		row[x-1] = Cell{' ', row[x-1].S}
	}
	end := x + w
	if end < g.W && row[end].R == 0 { // the left half of a wide rune
		row[end] = Cell{' ', row[end].S}
	}
	row[x] = Cell{r, s}
	if w == 2 {
		row[x+1] = Cell{0, s}
	}
}

// Text writes s from x on row y, stopping before column limit, and
// returns the column after the last cell written.
func (g *Grid) Text(x, y int, s string, st Style, limit int) int {
	limit = min(limit, g.W)
	for _, r := range s {
		w := runeWidth(printable(r))
		if w == 0 {
			continue
		}
		if x+w > limit {
			break
		}
		g.Set(x, y, r, st)
		x += w
	}
	return x
}

// Fill sets every cell of a rectangle.
func (g *Grid) Fill(x, y, w, h int, r rune, s Style) {
	for j := max(y, 0); j < min(y+h, g.H); j++ {
		for i := max(x, 0); i < min(x+w, g.W); i++ {
			g.Set(i, j, r, s)
		}
	}
}

// String is the grid's text, one line per row with trailing spaces cut,
// for tests.
func (g *Grid) String() string {
	var b strings.Builder
	for y := 0; y < g.H; y++ {
		var line strings.Builder
		for x := 0; x < g.W; x++ {
			if r := g.At(x, y).R; r != 0 {
				line.WriteRune(r)
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// Screen draws frames on a terminal, sending only the cells that changed
// since the last frame.
type Screen struct {
	w            io.Writer
	front, back  Grid
	full         bool
	CurX, CurY   int  // where the cursor goes after a frame
	CurOn        bool // whether it shows
	out          []byte
	cur          Style
	px, py       int // where the terminal's cursor is, or -1
	styleUnknown bool
}

// NewScreen makes a screen of cols × rows on w. The first Flush clears
// the terminal and draws everything.
func NewScreen(w io.Writer, cols, rows int) *Screen {
	s := &Screen{w: w}
	s.Resize(cols, rows)
	return s
}

// Resize changes the size; the next Flush redraws everything.
func (s *Screen) Resize(cols, rows int) {
	s.front, s.back = newGrid(cols, rows), newGrid(cols, rows)
	s.full = true
}

// Redraw makes the next Flush redraw everything, for when something else
// may have written to the terminal.
func (s *Screen) Redraw() { s.full = true }

// Grid is the back buffer: draw the next frame on it, then Flush.
func (s *Screen) Grid() *Grid { return &s.back }

// Flush sends the difference between the last frame and the back buffer,
// in one write, then makes the back buffer the last frame.
func (s *Screen) Flush() error {
	s.out = append(s.out[:0], "\x1b[?25l"...) // hide the cursor while drawing
	s.px, s.py = -1, -1
	if s.full {
		s.out = append(s.out, "\x1b[0m\x1b[H\x1b[2J"...)
		s.front.Clear()
		s.cur, s.styleUnknown = Style{}, false
		s.full = false
	} else {
		s.styleUnknown = true
	}
	g, f := &s.back, &s.front
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			i := y*g.W + x
			c := g.c[i]
			if c == f.c[i] || c.R == 0 {
				continue
			}
			if s.px != x || s.py != y {
				s.out = append(s.out, "\x1b["...)
				s.out = strconv.AppendInt(s.out, int64(y+1), 10)
				s.out = append(s.out, ';')
				s.out = strconv.AppendInt(s.out, int64(x+1), 10)
				s.out = append(s.out, 'H')
			}
			if s.styleUnknown || c.S != s.cur {
				s.out = sgr(s.out, c.S)
				s.cur, s.styleUnknown = c.S, false
			}
			s.out = utf8.AppendRune(s.out, c.R)
			s.px, s.py = x+runeWidth(c.R), y
		}
	}
	if s.cur != (Style{}) {
		s.out = append(s.out, "\x1b[0m"...)
		s.cur = Style{}
	}
	if s.CurOn && s.CurX >= 0 && s.CurY >= 0 && s.CurX < g.W && s.CurY < g.H {
		s.out = append(s.out, "\x1b["...)
		s.out = strconv.AppendInt(s.out, int64(s.CurY+1), 10)
		s.out = append(s.out, ';')
		s.out = strconv.AppendInt(s.out, int64(s.CurX+1), 10)
		s.out = append(s.out, "H\x1b[?25h"...)
	}
	copy(f.c, g.c)
	_, err := s.w.Write(s.out)
	return err
}

// sgr appends the escape that sets exactly style st.
func sgr(b []byte, st Style) []byte {
	b = append(b, "\x1b[0"...)
	for i, code := range []string{"1", "2", "3", "4", "7", "9"} {
		if st.A&(1<<i) != 0 {
			b = append(b, ';')
			b = append(b, code...)
		}
	}
	b = color(b, st.FG, 30, 90)
	b = color(b, st.BG, 40, 100)
	return append(b, 'm')
}

func color(b []byte, c Color, base, bright int) []byte {
	if c == Default || c > 16 {
		return b
	}
	n := base + int(c) - 1
	if c > 8 {
		n = bright + int(c) - 9
	}
	b = append(b, ';')
	return strconv.AppendInt(b, int64(n), 10)
}
