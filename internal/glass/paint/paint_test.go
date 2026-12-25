package paint

import (
	"bytes"
	"flag"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sumi/internal/glass/css"
	"sumi/internal/glass/font"
	"sumi/internal/glass/html"
	"sumi/internal/glass/layout"
	"sumi/internal/md"
)

var update = flag.Bool("update", false, "rewrite testdata/golden.png")

// gradient is a 32×12 test picture: red across, blue down.
func gradient() image.Image {
	m := image.NewNRGBA(image.Rect(0, 0, 32, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 32; x++ {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 8), 80, uint8(y * 21), 255})
		}
	}
	return m
}

var fonts layout.Fonts

func goFonts(t testing.TB) layout.Fonts {
	if fonts == nil {
		set, err := font.Go()
		if err != nil {
			t.Fatal(err)
		}
		fonts = layout.GoFonts(set, font.NewCache(4<<20))
	}
	return fonts
}

func page(t testing.TB, src string, w float64) *layout.Page {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	st := css.Compute(doc, css.DocumentSheets(doc, nil), css.Env{Media: css.Media{Width: w, Height: 600}})
	img := func(src string, _ int) (image.Image, error) {
		if src == "grad" {
			return gradient(), nil
		}
		return nil, os.ErrNotExist
	}
	return layout.Layout(doc, st, layout.Config{Width: w, Height: 600, Fonts: goFonts(t), Image: img})
}

func goldenPage(t testing.TB) *layout.Page {
	src, err := os.ReadFile("testdata/page.html")
	if err != nil {
		t.Fatal(err)
	}
	return page(t, string(src), 640)
}

func frame(p *Painter, w, h, sx, sy int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	p.Paint(img, sx, sy)
	return img
}

func TestGolden(t *testing.T) {
	got := frame(New(goldenPage(t)), 640, 480, 0, 0)
	path := filepath.Join("testdata", "golden.png")
	if *update {
		var b bytes.Buffer
		if err := png.Encode(&b, got); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if n, at := diff(got, want); n > 0 {
		t.Errorf("%d pixels differ from the golden image, the first at %v (run with -update and look)", n, at)
	}
}

// diff counts differing pixels and returns the first.
func diff(a *image.RGBA, b image.Image) (int, image.Point) {
	n, first := 0, image.Point{-1, -1}
	if a.Bounds() != b.Bounds() {
		return a.Bounds().Dx() * a.Bounds().Dy(), first
	}
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			r1, g1, b1, a1 := a.At(x, y).RGBA()
			r2, g2, b2, a2 := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				if n == 0 {
					first = image.Point{x, y}
				}
				n++
			}
		}
	}
	return n, first
}

// TestStrips: painting strip by strip gives the whole frame's pixels, at
// any strip height and any scroll offset.
func TestStrips(t *testing.T) {
	p := New(goldenPage(t))
	for _, sc := range []image.Point{{0, 0}, {0, 37}, {5, 123}, {-3, -10}} {
		whole := frame(p, 640, 400, sc.X, sc.Y)
		for _, h := range []int{1, 7, 64, 100, 399} {
			strips := image.NewRGBA(whole.Rect)
			for y := 0; y < 400; y += h {
				s := strips.SubImage(image.Rect(0, y, 640, min(400, y+h))).(*image.RGBA)
				p.Paint(s, sc.X, sc.Y)
			}
			if !bytes.Equal(strips.Pix, whole.Pix) {
				n, at := diff(strips, whole)
				t.Errorf("scroll %v, strips of %d: %d pixels differ, first at %v", sc, h, n, at)
			}
		}
	}
}

// TestScroll: scrolling by k rows shows row y+k at y.
func TestScroll(t *testing.T) {
	p := New(goldenPage(t))
	top := frame(p, 640, 400, 0, 0)
	down := frame(p, 640, 300, 0, 100)
	for y := 0; y < 300; y++ {
		a := top.Pix[top.PixOffset(0, y+100):top.PixOffset(0, y+101)]
		b := down.Pix[down.PixOffset(0, y):down.PixOffset(0, y+1)]
		if !bytes.Equal(a, b) {
			t.Fatalf("row %d scrolled by 100 differs from row %d", y, y+100)
		}
	}
}

func rgba(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x, y) }

func items(its ...layout.Item) *Painter {
	for i := range its {
		its[i].Link = -1
	}
	return New(&layout.Page{Items: its, Width: 40, Height: 40})
}

func TestPrimitives(t *testing.T) {
	red := color.NRGBA{255, 0, 0, 255}
	// A rect snaps to the nearest pixel edges, and the canvas is white.
	img := frame(items(layout.Item{Kind: layout.KRect, X: 2.4, Y: 1.6, W: 3.2, H: 2, Color: red}), 10, 10, 0, 0)
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			in := x >= 2 && x < 6 && y >= 2 && y < 4
			if c := rgba(img, x, y); (c == color.RGBA{255, 0, 0, 255}) != in || !in && c != (color.RGBA{255, 255, 255, 255}) {
				t.Fatalf("rect pixel (%d,%d) = %v", x, y, c)
			}
		}
	}
	// Half-transparent red over white is pink.
	img = frame(items(layout.Item{Kind: layout.KRect, W: 4, H: 4, Color: color.NRGBA{255, 0, 0, 128}}), 4, 4, 0, 0)
	if c := rgba(img, 1, 1); c != (color.RGBA{255, 127, 127, 255}) {
		t.Errorf("translucent rect %v", c)
	}
	// A translucent canvas is laid over white.
	if c := New(&layout.Page{Background: color.NRGBA{0, 0, 0, 128}}).Background(); c != (color.RGBA{127, 127, 127, 255}) {
		t.Errorf("canvas %v", c)
	}
	// Disc: centre filled. Circle: centre empty, rim filled.
	img = frame(items(layout.Item{Kind: layout.KDisc, X: 0, Y: 0, W: 10, H: 10, Color: red},
		layout.Item{Kind: layout.KCircle, X: 20, Y: 0, W: 10, H: 10, Color: red}), 40, 10, 0, 0)
	if c := rgba(img, 5, 5); c.G > 10 {
		t.Errorf("disc centre %v", c)
	}
	if c := rgba(img, 25, 5); c.G < 245 {
		t.Errorf("circle centre %v, want white", c)
	}
	if c := rgba(img, 20, 5); c.G > 100 {
		t.Errorf("circle rim %v", c)
	}
	// Checkboxes.
	img = frame(items(layout.Item{Kind: layout.KCheckbox, W: 13, H: 13},
		layout.Item{Kind: layout.KCheckbox, X: 20, W: 13, H: 13, Checked: true}), 40, 13, 0, 0)
	if c := rgba(img, 0, 6); c != checkEdge {
		t.Errorf("checkbox edge %v", c)
	}
	if c := rgba(img, 6, 3); c != white {
		t.Errorf("unchecked inside %v", c)
	}
	if c := rgba(img, 21, 1); c != checkBlue {
		t.Errorf("checked fill %v", c)
	}
}

func TestBorders(t *testing.T) {
	c := color.NRGBA{0, 0, 200, 255}
	b := func(s css.BorderStyle, w float64) *image.RGBA {
		return frame(items(layout.Item{Kind: layout.KBorder, X: 0, Y: 0, W: 30, H: 30,
			Widths: [4]float64{w, w, w, w}, Styles: [4]css.BorderStyle{s, s, s, s}, Colors: [4]color.NRGBA{c, c, c, c}}), 30, 30, 0, 0)
	}
	blue := color.RGBA{0, 0, 200, 255}
	img := b(css.BorderSolid, 2.4)
	if rgba(img, 15, 1) != blue || rgba(img, 15, 2) == blue || rgba(img, 28, 15) != blue || rgba(img, 15, 15) == blue {
		t.Error("solid 2.4px should round to 2px sides")
	}
	img = b(css.BorderDashed, 2)
	if rgba(img, 1, 0) != blue || rgba(img, 7, 0) == blue || rgba(img, 13, 0) != blue {
		t.Error("dashes are 6px on, 6px off along the top")
	}
	img = b(css.BorderDotted, 2)
	if rgba(img, 1, 0) != blue || rgba(img, 3, 0) == blue {
		t.Error("dots are 2px on, 2px off")
	}
	img = b(css.BorderDouble, 6)
	if rgba(img, 15, 0) != blue || rgba(img, 15, 3) == blue || rgba(img, 15, 5) != blue {
		t.Error("double: two 2px lines with a gap")
	}
	img = b(css.BorderInset, 3)
	if top, bot := rgba(img, 15, 1), rgba(img, 15, 28); !(top.B < 200 && bot.B > 200 && bot.R > 0) {
		t.Errorf("inset: top %v should be darker, bottom %v lighter", top, bot)
	}
	img = b(css.BorderOutset, 3)
	if top, bot := rgba(img, 15, 1), rgba(img, 15, 28); !(top.B > 200 && top.R > 0 && bot.B < 200) {
		t.Errorf("outset: top %v, bottom %v", top, bot)
	}
	img = b(css.BorderGroove, 4)
	if o, i := rgba(img, 15, 0), rgba(img, 15, 3); o == i {
		t.Error("groove halves should differ")
	}
}

func TestImages(t *testing.T) {
	// 2×2 checker, scaled to 4×4, and averaged down to 1×1.
	m := image.NewRGBA(image.Rect(0, 0, 2, 2))
	m.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	m.SetRGBA(1, 1, color.RGBA{255, 0, 0, 255})
	m.SetRGBA(1, 0, color.RGBA{0, 0, 255, 255})
	m.SetRGBA(0, 1, color.RGBA{0, 0, 255, 255})
	img := frame(items(layout.Item{Kind: layout.KImage, W: 4, H: 4, Img: m}, layout.Item{Kind: layout.KImage, X: 6, W: 1, H: 1, Img: m},
		layout.Item{Kind: layout.KImage, X: 8, W: 2, H: 2, Img: m}), 10, 4, 0, 0)
	if rgba(img, 0, 0).R != 255 || rgba(img, 1, 1).R != 255 || rgba(img, 2, 0).B != 255 || rgba(img, 3, 3).R != 255 {
		t.Error("upscaled checker wrong")
	}
	if c := rgba(img, 6, 0); c.R != 127 || c.B != 127 {
		t.Errorf("downscaled average %v", c)
	}
	if rgba(img, 8, 0).R != 255 || rgba(img, 9, 0).B != 255 {
		t.Error("same-size copy wrong")
	}
	// Paletted and Gray go through their fast paths; a translucent pixel blends.
	pal := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.NRGBA{0, 255, 0, 128}})
	gray := image.NewGray(image.Rect(0, 0, 1, 1))
	gray.Pix[0] = 50
	img = frame(items(layout.Item{Kind: layout.KImage, W: 2, H: 2, Img: pal}, layout.Item{Kind: layout.KImage, X: 2, W: 2, H: 2, Img: gray}), 4, 2, 0, 0)
	if c := rgba(img, 0, 0); c.G != 255 || c.R != 127 {
		t.Errorf("translucent paletted pixel %v", c)
	}
	if c := rgba(img, 3, 1); c != (color.RGBA{50, 50, 50, 255}) {
		t.Errorf("gray pixel %v", c)
	}
}

// TestSymbols: what the fonts lack is drawn, inside its advance; text
// that the fonts have is drawn from the font.
func TestSymbols(t *testing.T) {
	p := page(t, `<body style="margin:0;font-size:32px"><span>✓</span>`, 200)
	img := frame(New(p), 60, 40, 0, 0)
	inked := 0
	for y := 0; y < 40; y++ {
		for x := 0; x < 60; x++ {
			if c := rgba(img, x, y); c.R < 128 {
				inked++
				if x > 25 { // advance 0.75 em = 24 px
					t.Fatalf("tick ink at x=%d, past its advance", x)
				}
			}
		}
	}
	if inked < 40 {
		t.Errorf("only %d pixels inked for ✓", inked)
	}
	// .notdef for a glyph with no drawing: 墨 shows the font's box.
	p = page(t, `<body style="margin:0;font-size:32px">墨`, 200)
	if n := ink(frame(New(p), 60, 40, 0, 0)); n < 40 {
		t.Errorf("notdef drew %d pixels", n)
	}
	var pt Painter
	if pt.symbol(image.NewRGBA(image.Rect(0, 0, 1, 1)), 'x', 0, 0, 16, 8, color.RGBA{}) {
		t.Error("x is not a fallback symbol")
	}
}

func ink(img *image.RGBA) int {
	n := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] < 128 {
			n++
		}
	}
	return n
}

// TestFarItems: items far down a page are found through the index, and
// strips above them don't visit them.
func TestFarItems(t *testing.T) {
	var its []layout.Item
	for i := 0; i < 2000; i++ {
		its = append(its, layout.Item{Kind: layout.KRect, Y: float64(i * 10), W: 10, H: 5, Color: color.NRGBA{0, 0, 0, 255}})
	}
	p := items(its...)
	img := frame(p, 10, 10, 0, 15000)
	if rgba(img, 1, 1).R != 0 || rgba(img, 1, 6).R != 255 {
		t.Error("rows at 15000 not painted")
	}
	if len(p.buckets) != (19995+bucket-1)/bucket+1 && len(p.buckets) != 19995/bucket+1 {
		t.Errorf("%d buckets", len(p.buckets))
	}
}

func BenchmarkTasksFrame(b *testing.B) {
	src, err := os.ReadFile("../../../docs/TASKS.md")
	if err != nil {
		b.Fatal(err)
	}
	p := New(page(b, md.String(string(src), md.Options{}), 1920))
	strip := image.NewRGBA(image.Rect(0, 0, 1920, 64))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for y := 0; y < 1080; y += 64 {
			strip.Rect = image.Rect(0, y, 1920, y+64)
			p.Paint(strip, 0, 0)
		}
	}
}

func FuzzPaint(f *testing.F) {
	for _, s := range []string{
		`<p style="border:3px dashed red;width:1000000px">x</p>`, `<ul><li style="font-size:500px">a</ul>`,
		`<span style="border:2px dotted;padding:9999px">x</span>`, "✓✗✅↳↗☐☑☒ 墨", `<input type=checkbox checked>`,
		`<div style="margin-top:-500px;background:blue;height:9000px">z</div>`,
	} {
		f.Add(s, int16(0), int16(0))
	}
	f.Fuzz(func(t *testing.T, src string, sx, sy int16) {
		p := New(page(t, src, 300))
		img := image.NewRGBA(image.Rect(0, 0, 64, 48))
		p.Paint(img, int(sx), int(sy))
		p.Paint(img.SubImage(image.Rect(0, 20, 64, 30)).(*image.RGBA), int(sx), int(sy))
	})
}
