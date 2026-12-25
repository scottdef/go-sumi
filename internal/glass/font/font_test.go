package font

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/golden.txt and testdata/sample.png")

func loadSet(t testing.TB) *Set {
	t.Helper()
	s, err := Go()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestEmbedded checks the vendored files against the hashes recorded in
// gofont/README when they were fetched.
func TestEmbedded(t *testing.T) {
	f, err := os.Open("gofont/README")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fs := strings.Fields(sc.Text()); len(fs) == 2 && strings.HasSuffix(fs[1], ".ttf") {
			want[fs[1]] = fs[0]
		}
	}
	if len(want) != 8 {
		t.Fatalf("README lists %d fonts, want 8", len(want))
	}
	for name, sum := range want {
		b, err := os.ReadFile("gofont/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != sum {
			t.Errorf("%s: sha256 differs from README", name)
		}
	}
	s := loadSet(t)
	for i, f := range append(s.Sans[:], s.Mono[:]...) {
		wantName := "Go"
		if i >= 4 {
			wantName = "Go Mono"
		}
		if f.Name() != wantName || f.UnitsPerEm() != 2048 || f.NumGlyphs() < 600 {
			t.Errorf("font %d: %q, %d upem, %d glyphs", i, f.Name(), f.UnitsPerEm(), f.NumGlyphs())
		}
	}
	if s.Pick(false, Style{Bold: true}) != s.Sans[2] || s.Pick(true, Style{Italic: true}) != s.Mono[1] {
		t.Error("Pick")
	}
	if !strings.Contains(License(), "Redistribution and use") {
		t.Error("License is not the BSD text")
	}
}

// rawAdvance reads glyph g's advance straight from the file, apart from
// the parser.
func rawAdvance(t *testing.T, file string, r rune) (adv int, g int) {
	b, err := os.ReadFile("gofont/" + file)
	if err != nil {
		t.Fatal(err)
	}
	tab := map[string][]byte{}
	n := int(binary.BigEndian.Uint16(b[4:]))
	for i := 0; i < n; i++ {
		rec := b[12+16*i:]
		off, ln := binary.BigEndian.Uint32(rec[8:]), binary.BigEndian.Uint32(rec[12:])
		tab[string(rec[:4])] = b[off : off+ln]
	}
	// cmap format 4, linear scan.
	cm := tab["cmap"]
	var sub []byte
	for i := 0; i < int(binary.BigEndian.Uint16(cm[2:])); i++ {
		rec := cm[4+8*i:]
		if binary.BigEndian.Uint16(rec) == 3 && binary.BigEndian.Uint16(rec[2:]) == 1 {
			sub = cm[binary.BigEndian.Uint32(rec[4:]):]
		}
	}
	segs := int(binary.BigEndian.Uint16(sub[6:])) / 2
	for s := 0; s < segs; s++ {
		end := int(binary.BigEndian.Uint16(sub[14+2*s:]))
		start := int(binary.BigEndian.Uint16(sub[16+2*segs+2*s:]))
		delta := int(binary.BigEndian.Uint16(sub[16+4*segs+2*s:]))
		ro := int(binary.BigEndian.Uint16(sub[16+6*segs+2*s:]))
		if int(r) < start || int(r) > end {
			continue
		}
		if ro == 0 {
			g = (int(r) + delta) & 0xffff
		} else {
			at := 16 + 6*segs + 2*s + ro + 2*(int(r)-start)
			g = (int(binary.BigEndian.Uint16(sub[at:])) + delta) & 0xffff
		}
		break
	}
	nh := int(binary.BigEndian.Uint16(tab["hhea"][34:]))
	i := min(g, nh-1)
	return int(binary.BigEndian.Uint16(tab["hmtx"][4*i:])), g
}

func TestCmapAndAdvances(t *testing.T) {
	s := loadSet(t)
	for _, c := range []struct {
		file string
		f    *Font
	}{{"Go-Regular.ttf", s.Sans[0]}, {"Go-Mono.ttf", s.Mono[0]}, {"Go-Bold-Italic.ttf", s.Sans[3]}} {
		for _, r := range "AZaz09 .,;—é→§×" {
			adv, g := rawAdvance(t, c.file, r)
			if got := int(c.f.Index(r)); got != g {
				t.Errorf("%s %q: glyph %d, raw %d", c.file, r, got, g)
			}
			if got := c.f.Advance(c.f.Index(r)); got != adv {
				t.Errorf("%s %q: advance %d, raw %d", c.file, r, got, adv)
			}
		}
	}
	mono := s.Mono[0].Face(14, nil)
	w := mono.Advance('M')
	for r := rune(32); r < 127; r++ {
		if a := mono.Advance(r); a != w {
			t.Errorf("Go Mono %q advance %v, want %v", r, a, w)
		}
	}
	if s.Sans[0].Index(0x10FFFF) != 0 || s.Sans[0].Index(-1) != 0 {
		t.Error("out-of-range runes map to a glyph")
	}
	fc := s.Sans[0].Face(32, nil)
	if a, d := fc.Ascent(), fc.Descent(); !(a > 20 && a < 40 && d > 4 && d < 16) {
		t.Errorf("ascent %v descent %v at 32px", a, d)
	}
}

// TestDocCoverage reports which of the runes in sumi's docs the Go fonts
// lack; glass draws those as .notdef boxes.
func TestDocCoverage(t *testing.T) {
	s := loadSet(t)
	missing := map[rune]int{}
	total := 0
	for _, name := range []string{"PLAN.md", "TASKS.md", "CHECKLIST.md"} {
		b, err := os.ReadFile("../../../docs/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range string(b) {
			if r < 32 {
				continue
			}
			total++
			if s.Sans[0].Index(r) == 0 {
				missing[r]++
			}
		}
	}
	var list []string
	n := 0
	for r, k := range missing {
		list = append(list, fmt.Sprintf("%c U+%04X ×%d", r, r, k))
		n += k
	}
	t.Logf("%d of %d characters in sumi's docs have no Go glyph: %s", n, total, strings.Join(list, ", "))
	if n*1000 > total { // fewer than 1 in 1,000
		t.Errorf("too many missing: %d of %d", n, total)
	}
}

// TestComposite builds glyf and loca by hand, since the Go fonts have no
// composite glyphs: glyph 1 is a 100-unit square, glyph 2 is that square
// plus a copy moved by (200, 50) at half size, and glyph 3 includes
// itself, which the depth cap must stop.
func TestComposite(t *testing.T) {
	be := func(v ...int) []byte {
		var b []byte
		for _, x := range v {
			b = append(b, byte(uint16(x)>>8), byte(x))
		}
		return b
	}
	square := append(be(1, 0, 0, 100, 100, 3, 0), 1, 1, 1, 1) // one contour, ends at 3, no hints, 4 on-curve flags
	square = append(square, be(0, 100, 0, -100)...)           // x deltas
	square = append(square, be(0, 0, 100, 0)...)              // y deltas
	comp := be(-1, 0, 0, 250, 100,
		0x0023, 1, 0, 0, // words, xy, more
		0x000b, 1, 200, 50, 0x2000) // words, xy, scale 0.5
	self := be(-1, 0, 0, 1, 1, 0x0003, 3, 0, 0)
	var glyf []byte
	loca := be(0)
	for _, g := range [][]byte{nil, square, comp, self} {
		glyf = append(glyf, g...)
		if len(glyf)%2 == 1 {
			glyf = append(glyf, 0)
		}
		loca = append(loca, be(len(glyf)/2)...)
	}
	f := &Font{numGlyphs: 4, glyf: string(glyf), loca: string(loca)}
	o := f.LoadOutline(2)
	if len(o.Segs) != 8 || o.XMin != 0 || o.XMax != 250 || o.YMin != 0 || o.YMax != 100 {
		t.Fatalf("composite: %d segments, box %v..%v × %v..%v", len(o.Segs), o.XMin, o.XMax, o.YMin, o.YMax)
	}
	if s := o.Segs[5]; s.P0 != (Point{250, 50}) && s.P2 != (Point{250, 50}) && o.Segs[4].P2 != (Point{250, 50}) {
		t.Errorf("second component not at (200,50)×0.5: %+v", o.Segs[4:])
	}
	if c := coverage(Rasterize(o, 1, 0, nil)); math.Abs(c-12500) > 1 {
		t.Errorf("composite area %.1f, want 10000 + 2500", c)
	}
	if o := f.LoadOutline(3); len(o.Segs) != 0 {
		t.Errorf("self-including glyph gave %d segments", len(o.Segs))
	}
}

// poly builds an outline from closed polygons in font units (scale 1).
func poly(rings ...[]Point) Outline {
	var o Outline
	for _, r := range rings {
		for i := range r {
			o.Segs = append(o.Segs, Seg{P0: r[i], P2: r[(i+1)%len(r)], Line: true})
		}
	}
	o.bounds()
	return o
}

func coverage(m Mask) float64 {
	s := 0.0
	for _, a := range m.A {
		s += float64(a)
	}
	return s / 255
}

func TestRasterExact(t *testing.T) {
	// A 4×3 square on pixel boundaries: every pixel exactly full.
	m := Rasterize(poly([]Point{{0, 0}, {4, 0}, {4, 3}, {0, 3}}), 1, 0, nil)
	if m.W != 4 || m.H != 3 || m.X != 0 || m.Y != -3 {
		t.Fatalf("square mask %dx%d at %d,%d", m.W, m.H, m.X, m.Y)
	}
	for i, a := range m.A {
		if a != 255 {
			t.Fatalf("square pixel %d = %d", i, a)
		}
	}
	// Moved half a pixel right: the edge columns are half covered.
	m = Rasterize(poly([]Point{{0, 0}, {4, 0}, {4, 3}, {0, 3}}), 1, 0.5, nil)
	if m.W != 5 || m.A[0] != 128 || m.A[1] != 255 || m.A[4] != 128 {
		t.Errorf("offset square: %dx%d row %v", m.W, m.H, m.A[:m.W])
	}
	// Winding the other way gives the same coverage.
	m2 := Rasterize(poly([]Point{{0, 0}, {0, 3}, {4, 3}, {4, 0}}), 1, 0.5, nil)
	if string(m2.A) != string(m.A) {
		t.Error("reversed winding differs")
	}
	// A triangle: area 50 × 30 / 2.
	m = Rasterize(poly([]Point{{0.3, 0.2}, {50.3, 0.2}, {20.7, 30.2}}), 1, 0, nil)
	if c := coverage(m); math.Abs(c-750)/750 > 0.002 {
		t.Errorf("triangle coverage %.2f, want 750", c)
	}
	// A ring: outer square minus an inner one wound the other way.
	ring := poly([]Point{{0, 0}, {20, 0}, {20, 20}, {0, 20}}, []Point{{5, 5}, {5, 15}, {15, 15}, {15, 5}})
	m = Rasterize(ring, 1, 0, nil)
	if c := coverage(m); math.Abs(c-300) > 0.5 || m.A[10*m.W+10] != 0 {
		t.Errorf("ring coverage %.2f (want 300), centre %d", c, m.A[10*m.W+10])
	}
	// Polygons of known area, at several subpixel offsets: the coverage
	// accumulation itself is exact to float32 rounding.
	for _, n := range []int{3, 8, 64, 256} {
		for _, off := range []float64{0, 0.25, 0.37} {
			var ring []Point
			for i := 0; i < n; i++ {
				a := 2 * math.Pi * float64(i) / float64(n)
				ring = append(ring, Point{50 + 40*math.Cos(a), 50 + 40*math.Sin(a)})
			}
			want := 0.5 * float64(n) * 1600 * math.Sin(2*math.Pi/float64(n))
			if c := coverage(Rasterize(poly(ring), 1, off, nil)); math.Abs(c-want)/want > 0.0001 {
				t.Errorf("%d-gon at +%v: coverage %.3f, want %.3f", n, off, c, want)
			}
		}
	}
	// A circle of eight quadratic arcs. The arcs enclose the octagon plus
	// eight parabolic segments (2/3 of each control triangle); flattening
	// to 0.1 px may lose at most 2/3 × 0.1 px along the perimeter.
	var circ Outline
	const r = 40.0
	k := r / math.Cos(math.Pi/8)
	for i := 0; i < 8; i++ {
		a0, a1 := float64(i)*math.Pi/4, float64(i+1)*math.Pi/4
		am := (a0 + a1) / 2
		circ.Segs = append(circ.Segs, Seg{
			P0: Point{50 + r*math.Cos(a0), 50 + r*math.Sin(a0)},
			P1: Point{50 + k*math.Cos(am), 50 + k*math.Sin(am)},
			P2: Point{50 + r*math.Cos(a1), 50 + r*math.Sin(a1)},
		})
	}
	circ.bounds()
	m = Rasterize(circ, 1, 0.25, nil)
	half := math.Pi / 8
	exact := 8 * (0.5*r*r*math.Sin(2*half) + 2.0/3*0.5*(2*r*math.Sin(half))*(k-r*math.Cos(half)))
	slack := 2.0 / 3 * 0.1 * 2 * math.Pi * r
	if c := coverage(m); c > exact+0.5 || c < exact-slack {
		t.Errorf("circle coverage %.2f, want %.2f minus at most %.2f", c, exact, slack)
	}
	// Scale applies: the 4×3 square at scale 2.5 covers 75 px. Its top row
	// is half covered, which 8 bits store as 128/255.
	m = Rasterize(poly([]Point{{0, 0}, {4, 0}, {4, 3}, {0, 3}}), 2.5, 0, nil)
	if c, want := coverage(m), 75+10*(128.0/255-0.5); math.Abs(c-want) > 1e-9 {
		t.Errorf("scaled square %.4f, want %.4f", c, want)
	}
	if m := Rasterize(Outline{}, 1, 0, nil); m.W != 0 || len(m.A) != 0 {
		t.Error("empty outline drew something")
	}
	// A huge box is clipped to MaxMaskSide.
	m = Rasterize(poly([]Point{{0, 0}, {1e6, 0}, {1e6, 1e6}, {0, 1e6}}), 1, 0, nil)
	if m.W != MaxMaskSide || m.H != MaxMaskSide {
		t.Errorf("huge glyph mask %dx%d", m.W, m.H)
	}
}

// draw composites text into an image the way paint will, for the golden
// test and for a human to look at.
func draw(fc *Face, text string, img *image.Gray, x, y float64) float64 {
	prev := GlyphID(0)
	for _, r := range text {
		g := fc.Font.Index(r)
		x += fc.Kern(prev, g)
		m := fc.Glyph(g, x-math.Floor(x))
		ox, oy := int(math.Floor(x))+m.X, int(y)+m.Y
		for j := 0; j < m.H; j++ {
			for i := 0; i < m.W; i++ {
				p := image.Pt(ox+i, oy+j)
				if p.In(img.Rect) {
					v := 255 - int(img.GrayAt(p.X, p.Y).Y)
					v += int(m.A[j*m.W+i])
					img.SetGray(p.X, p.Y, color.Gray{uint8(255 - min(v, 255))})
				}
			}
		}
		x += fc.GlyphAdvance(g)
		prev = g
	}
	return x
}

func TestGolden(t *testing.T) {
	s := loadSet(t)
	cache := NewCache(1 << 20)
	img := image.NewGray(image.Rect(0, 0, 640, 200))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	lines := []struct {
		f    *Font
		size float64
		text string
	}{
		{s.Sans[0], 32, "Hamburgefonstiv é → §"},
		{s.Sans[2], 24, "Bold: sumi glass ≤ 20 MiB"},
		{s.Sans[1], 18, "Italic quick brown fox, 0123456789"},
		{s.Mono[0], 14, "func main() { fmt.Println(\"mono\") }"},
		{s.Sans[0], 11, "Small text at 11 px stays legible."},
	}
	y := 40.0
	h := sha256.New()
	for _, l := range lines {
		fc := l.f.Face(l.size, cache)
		draw(fc, l.text, img, 10, y)
		y += fc.Ascent() + fc.Descent() + fc.LineGap() + 6
	}
	h.Write(img.Pix)
	got := hex.EncodeToString(h.Sum(nil))
	if *update {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile("testdata/golden.txt", []byte(got+"\n"), 0o644)
		f, _ := os.Create("testdata/sample.png")
		png.Encode(f, img)
		f.Close()
		return
	}
	want, err := os.ReadFile("testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.TrimSpace(string(want)) {
		t.Errorf("render hash %s, golden %s (run with -update and look at testdata/sample.png)", got, want)
	}
}

func TestCache(t *testing.T) {
	f := loadSet(t).Sans[0]
	c := NewCache(64 << 10)
	for size := 10.0; size <= 40; size++ {
		fc := f.Face(size, c)
		for r := rune(33); r < 127; r++ {
			fc.Glyph(f.Index(r), 0)
		}
		if b := c.Bytes(); b > 64<<10 {
			t.Fatalf("cache holds %d bytes over its 64 KiB cap", b)
		}
	}
	fc := f.Face(12, c)
	a := fc.Glyph(f.Index('a'), 0.3)
	b := fc.Glyph(f.Index('a'), 0.3)
	if &a.A[0] != &b.A[0] {
		t.Error("a repeated glyph was not a cache hit")
	}
	if fc.Glyph(f.Index('a'), 0.5).X == a.X && string(fc.Glyph(f.Index('a'), 0.5).A) == string(a.A) {
		t.Error("subpixel positions share a mask")
	}
	if c.Len() == 0 {
		t.Error("empty cache")
	}
	// A glyph bigger than the whole cache is drawn but not kept.
	tiny := NewCache(128)
	if m := f.Face(100, tiny).Glyph(f.Index('W'), 0); m.W == 0 || tiny.Bytes() != 0 {
		t.Errorf("oversize glyph: %dx%d, cache %d", m.W, m.H, tiny.Bytes())
	}
}

func TestKern(t *testing.T) {
	// A version 0 kern table with one format 0 subtable: A,V = -150.
	k := []byte{0, 0, 0, 1, 0, 0, 0, 20, 0, 1, 0, 1, 0, 6, 0, 0, 0, 0, 0, 36, 0, 57, 0xff, 0x6a}
	var f Font
	f.parseKern(string(k))
	if f.Kern(36, 57) != -150 || f.Kern(57, 36) != 0 {
		t.Errorf("kern pairs %+v", f.kern)
	}
}

func TestParseErrors(t *testing.T) {
	real, _ := os.ReadFile("gofont/Go-Regular.ttf")
	for _, c := range []struct {
		name string
		b    []byte
	}{
		{"empty", nil},
		{"otf", []byte("OTTO\x00\x00\x00\x00")},
		{"truncated directory", real[:20]},
		{"truncated tables", real[:4000]},
	} {
		if _, err := Parse(c.b); err == nil {
			t.Errorf("%s parsed", c.name)
		}
	}
}

func FuzzFont(f *testing.F) {
	real, _ := os.ReadFile("gofont/Go-Regular.ttf")
	f.Add(real)
	f.Add(real[:2000])
	f.Fuzz(func(t *testing.T, b []byte) {
		fo, err := Parse(b)
		if err != nil {
			return
		}
		fc := fo.Face(20, nil)
		for g := 0; g < fo.NumGlyphs() && g < 12; g++ {
			m := fc.Glyph(GlyphID(g), 0.5)
			if m.W > MaxMaskSide || m.H > MaxMaskSide || len(m.A) != m.W*m.H {
				t.Fatalf("glyph %d: mask %dx%d with %d bytes", g, m.W, m.H, len(m.A))
			}
		}
		for _, r := range "Hé→" {
			fc.Advance(r)
			fo.Kern(fo.Index(r), 0)
		}
	})
}

func BenchmarkGlyphs16px(b *testing.B) {
	f := loadSet(b).Sans[0]
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		fc := f.Face(16, nil)
		for r := rune(33); r < 127; r++ {
			fc.Glyph(f.Index(r), 0)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*94), "ns/glyph")
}

// TestLoadCost: parsing all eight fonts reads them in place, so the heap
// grows by the parsed tables' headers, not the 1.3 MB of font data.
func TestLoadCost(t *testing.T) {
	if goSet != nil {
		t.Skip("fonts already loaded by an earlier test")
	}
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	loadSet(t)
	runtime.ReadMemStats(&b)
	grew := b.TotalAlloc - a.TotalAlloc
	t.Logf("loading 8 fonts allocated %d bytes", grew)
	if grew > 64<<10 {
		t.Errorf("loading the fonts allocated %d bytes; they should be read in place", grew)
	}
}
