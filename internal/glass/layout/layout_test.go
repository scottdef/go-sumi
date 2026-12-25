package layout

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"sumi/internal/glass/css"
	"sumi/internal/glass/font"
	"sumi/internal/glass/html"
	"sumi/internal/md"
	"sumi/internal/root"
)

// fake is a face where every glyph is half an em wide, the ascent is 0.8
// em and the descent 0.2 em, so geometry can be worked out by hand.
type fake struct{ size float64 }

func (f fake) Index(r rune) font.GlyphID           { return font.GlyphID(r) }
func (f fake) GlyphAdvance(g font.GlyphID) float64 { return f.size / 2 }
func (f fake) Kern(a, b font.GlyphID) float64      { return 0 }
func (f fake) Ascent() float64                     { return f.size * 0.8 }
func (f fake) Descent() float64                    { return f.size * 0.2 }

type fakeFonts struct{}

func (fakeFonts) Face(st *css.Style) Face { return fake{st.FontSize} }

type result struct {
	page *Page
	root *box
}

func lay(t testing.TB, src string, width float64, img func(string, int) (image.Image, error)) result {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	styles := css.Compute(doc, css.DocumentSheets(doc, nil), css.Env{Media: css.Media{Width: width, Height: 600}})
	p, rb := layoutTree(doc, styles, Config{Width: width, Height: 600, Fonts: fakeFonts{}, Image: img})
	return result{p, rb}
}

// box finds the box of the element with id.
func (r result) box(t testing.TB, id string) *box {
	t.Helper()
	var found *box
	var walk func(b *box)
	walk = func(b *box) {
		if b.node != nil && b.node.Type == html.Element {
			if v, _ := b.node.Get("id"); v == id && found == nil {
				found = b
			}
		}
		for _, k := range b.kids {
			walk(k)
		}
	}
	if r.root != nil {
		walk(r.root)
	}
	if found == nil {
		t.Fatalf("no box with id %q", id)
	}
	return found
}

// texts returns each text item's string and position.
func (r result) texts() []textAt {
	var out []textAt
	for _, it := range r.page.Items {
		if it.Kind == KText {
			out = append(out, textAt{runText(it), it.X, it.Baseline})
		}
	}
	return out
}

// runText spells a run back out: spaces are advances without glyphs, so
// a gap wider than the fake's glyph is a space.
func runText(it Item) string {
	var b strings.Builder
	end := 0.0
	adv := it.Face.GlyphAdvance(0)
	for i, g := range it.Glyphs {
		if i > 0 && float64(g.X)-end > 0.5 {
			b.WriteByte(' ')
		}
		b.WriteRune(rune(g.G))
		end = float64(g.X) + adv
	}
	return b.String()
}

type textAt struct {
	s    string
	x, y float64
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func geom(t *testing.T, b *box, x, y, w, h float64) {
	t.Helper()
	if !near(b.x, x) || !near(b.y, y) || !near(b.w, w) || !near(b.h, h) {
		t.Errorf("%s box at (%g, %g) %g×%g, want (%g, %g) %g×%g", b.node.Tag, b.x, b.y, b.w, b.h, x, y, w, h)
	}
}

const zero = "<style>body { margin: 0 }</style>"

func TestBlockFlow(t *testing.T) {
	r := lay(t, zero+`<div id=a style="margin:10px 0;height:20px"></div><div id=b style="margin:30px 0 5px;height:20px"></div><div id=c style="height:1px"></div>`, 400, nil)
	geom(t, r.box(t, "a"), 0, 10, 400, 20)
	geom(t, r.box(t, "b"), 0, 60, 400, 20) // 10 + 20 + max(10, 30)
	geom(t, r.box(t, "c"), 0, 85, 400, 1)

	// Negative margins: the largest positive plus the most negative.
	r = lay(t, zero+`<div style="margin-bottom:20px;height:10px"></div><div id=b style="margin-top:-5px;height:10px"></div>`, 400, nil)
	geom(t, r.box(t, "b"), 0, 25, 400, 10)

	// A parent without top border or padding shares its first child's margin.
	r = lay(t, zero+`<div id=p style="margin-top:10px"><div id=c style="margin-top:25px;height:5px"></div></div><div id=n style="height:1px"></div>`, 400, nil)
	geom(t, r.box(t, "p"), 0, 25, 400, 5)
	geom(t, r.box(t, "c"), 0, 25, 400, 5)
	geom(t, r.box(t, "n"), 0, 30, 400, 1)

	// Padding stops it.
	r = lay(t, zero+`<div id=p style="margin-top:10px;padding-top:1px"><div id=c style="margin:25px 0;height:5px"></div></div>`, 400, nil)
	geom(t, r.box(t, "p"), 0, 10, 400, 1+25+5) // its bottom margin still escapes
	geom(t, r.box(t, "c"), 0, 36, 400, 5)

	// The last child's bottom margin escapes a parent without bottom edges.
	r = lay(t, zero+`<div id=p><div style="margin-bottom:40px;height:5px"></div></div><div id=n style="margin-top:10px;height:1px"></div>`, 400, nil)
	geom(t, r.box(t, "p"), 0, 0, 400, 5)
	geom(t, r.box(t, "n"), 0, 45, 400, 1)

	// An empty block's margins collapse through it.
	r = lay(t, zero+`<div style="height:5px"></div><div style="margin:10px 0"></div><div id=b style="margin-top:20px;height:1px"></div>`, 400, nil)
	geom(t, r.box(t, "b"), 0, 25, 400, 1)

	// The root's margins don't collapse with body's: body's 8px stays.
	r = lay(t, `<p id=p style="margin-top:4px">x`, 400, nil)
	if b := r.box(t, "p"); !near(b.y, 8) {
		t.Errorf("p at %g, want 8 (body margin wins)", b.y)
	}
}

func TestWidths(t *testing.T) {
	r := lay(t, zero+`<div id=a style="width:100px;margin:0 auto;padding:5px;border:2px solid">`, 400, nil)
	geom(t, r.box(t, "a"), 143, 0, 114, 14) // (400 − 114) / 2
	r = lay(t, zero+`<div id=a style="max-width:50%;margin-left:auto;height:1px">`, 400, nil)
	geom(t, r.box(t, "a"), 200, 0, 200, 1)
	r = lay(t, zero+`<div id=a style="width:10px;min-width:30px;height:1px">`, 400, nil)
	geom(t, r.box(t, "a"), 0, 0, 30, 1)
	r = lay(t, zero+`<div style="padding:0 10%"><div id=a style="margin-left:20px;height:1px"></div></div>`, 400, nil)
	geom(t, r.box(t, "a"), 60, 0, 300, 1)
	// hr: a 1px inset border on each side.
	r = lay(t, zero+`<hr id=h>`, 400, nil)
	if b := r.box(t, "h"); !near(b.h, 2) || !near(b.y, 8) {
		t.Errorf("hr at %g height %g, want 8 and 2", b.y, b.h)
	}
}

// At 16px, the fake's glyphs are 8px wide and a normal line is 19.2px
// with the baseline 14.4px down.
func TestLines(t *testing.T) {
	r := lay(t, zero+`<p id=p style="margin:0;width:80px">aaaa  bbbb
	cccc</p>`, 400, nil)
	if p := r.box(t, "p"); !near(p.h, 2*19.2) {
		t.Errorf("two lines are %g tall, want 38.4", p.h)
	}
	want := []textAt{{"aaaa bbbb", 0, 14.4}, {"cccc", 0, 33.6}}
	if got := r.texts(); !equalTexts(got, want) {
		t.Errorf("lines %v, want %v", got, want)
	}

	// Collapsible spaces collapse across elements and vanish at line ends.
	r = lay(t, zero+`<p style="margin:0"> a <b> b </b> <i> c</i> </p>`, 400, nil)
	if got, want := r.texts(), []textAt{{"a", 0, 14.4}, {"b", 16, 14.4}, {"c", 32, 14.4}}; !equalTexts(got, want) {
		t.Errorf("spaces %v, want %v", got, want)
	}

	// A word wider than the line breaks where it must.
	r = lay(t, zero+`<p style="margin:0;width:40px">abcdefghijkl x</p>`, 400, nil)
	if got, want := r.texts(), []textAt{{"abcde", 0, 14.4}, {"fghij", 0, 33.6}, {"kl x", 0, 52.8}}; !equalTexts(got, want) {
		t.Errorf("long word %v, want %v", got, want)
	}

	// nowrap overflows instead.
	r = lay(t, zero+`<p style="margin:0;width:40px;white-space:nowrap">aaaa bbbb</p>`, 400, nil)
	if got := r.texts(); len(got) != 1 || got[0].s != "aaaa bbbb" {
		t.Errorf("nowrap %v", got)
	}

	// <br> breaks; two make an empty line; a trailing one adds none.
	r = lay(t, zero+`<p id=p style="margin:0">a<br>b<br><br>c<br></p>`, 400, nil)
	if p := r.box(t, "p"); !near(p.h, 4*19.2) {
		t.Errorf("br: %g tall, want 4 lines", p.h)
	}

	// Hyphens and CJK give break opportunities inside a word.
	r = lay(t, zero+`<p style="margin:0;width:48px">well-known 墨墨墨墨墨墨墨</p>`, 400, nil)
	got := r.texts()
	if len(got) != 4 || got[0].s != "well-" || got[1].s != "known" || got[2].s != "墨墨墨墨墨墨" {
		t.Errorf("break opportunities %v", got)
	}
}

func TestBreakOpportunities(t *testing.T) {
	// No space between </code> and ")": the pair moves to the next line
	// together, as one word would.
	r := lay(t, zero+`<p style="margin:0;width:96px">aaaa bbb <code>Run</code>)? x</p>`, 400, nil)
	got := r.texts()
	if len(got) < 3 || got[0].s != "aaaa bbb" || got[1].s != "Run" || got[2].s != ")? x" || !near(got[1].y, got[2].y) {
		t.Errorf("glued words %v", got)
	}
	// In min-content, "bc" glued to "def" is one unbreakable piece: 5 glyphs.
	r = lay(t, zero+`<table style="border-spacing:0"><tr><td id=c style="padding:0">a <b>bc</b>def g</table>`, 400, nil)
	if mn, _ := (&layouter{cfg: &Config{Fonts: fakeFonts{}}, faces: map[*css.Style]Face{}}).intrinsic(r.box(t, "c")); !near(mn, 40) {
		t.Errorf("min-content %g, want 40", mn)
	}
	// A box opened just before the breaking word starts on the new line,
	// with its left edge.
	r = lay(t, zero+`<p style="margin:0;width:64px">aaaa <span style="padding-left:4px;background:red">bbbb</span></p>`, 400, nil)
	for _, it := range r.page.Items {
		if it.Kind == KRect && it.Color.R == 255 && (!near(it.X, 0) || !near(it.W, 36) || it.Y < 19) {
			t.Errorf("span background at %g+%g, y %g; want 0+36 on line 2", it.X, it.W, it.Y)
		}
	}
	if got := r.texts(); len(got) != 2 || !near(got[1].x, 4) {
		t.Errorf("span text %v", got)
	}
	// Atoms are opportunities: an image after a word may wrap.
	img := func(string, int) (image.Image, error) { return image.NewGray(image.Rect(0, 0, 30, 10)), nil }
	r = lay(t, zero+`<p style="margin:0;width:50px">aaaa<img src=x>bb</p>`, 400, img)
	if got := r.texts(); len(got) != 2 || got[1].s != "bb" || !near(got[1].x, 30) {
		t.Errorf("around an image %v", got)
	}
}

func equalTexts(a, b []textAt) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].s != b[i].s || !near(a[i].x, b[i].x) || !near(a[i].y, b[i].y) {
			return false
		}
	}
	return true
}

func TestPre(t *testing.T) {
	r := lay(t, zero+"<pre id=p style=\"margin:0\">a\tb  c\n\nd</pre>", 400, nil)
	if p := r.box(t, "p"); !near(p.h, 3*19.2) {
		t.Errorf("pre: %g tall, want 3 lines", p.h)
	}
	got := r.texts()
	if len(got) != 2 || got[0].s != "a b c" || !near(got[1].y, 2*19.2+14.4) {
		t.Fatalf("pre runs %v", got)
	}
	// The tab moves b to column 8: 8 × 8px.
	for _, it := range r.page.Items {
		if it.Kind == KText && len(it.Glyphs) >= 2 {
			if x := float64(it.Glyphs[1].X); !near(x, 64) {
				t.Errorf("after the tab, b at %g, want 64", x)
			}
			break
		}
	}
	// pre-wrap keeps spaces but wraps.
	r = lay(t, zero+`<p style="margin:0;width:40px;white-space:pre-wrap">ab   cd</p>`, 400, nil)
	if got := r.texts(); len(got) != 2 {
		t.Errorf("pre-wrap %v", got)
	}
}

func TestMixedSizes(t *testing.T) {
	// A 32px span raises the line: its half-leading box is 0.1 em above
	// a 0.8 em ascent, so the baseline drops to 3.2 + 25.6 = 28.8.
	r := lay(t, zero+`<p id=p style="margin:0">a<span style="font-size:32px">B</span>c</p>`, 400, nil)
	got := r.texts()
	if len(got) != 3 {
		t.Fatalf("runs %v", got)
	}
	for _, g := range got {
		if !near(g.y, 28.8) {
			t.Errorf("run %q on baseline %g, want 28.8", g.s, g.y)
		}
	}
	if p := r.box(t, "p"); !near(p.h, 1.2*32) { // the span's own line-height
		t.Errorf("line %g tall", p.h)
	}
	// sub drops a quarter em; line-height sets the line.
	r = lay(t, zero+`<p id=p style="margin:0;line-height:30px">a<sub>2</sub></p>`, 400, nil)
	got = r.texts()
	if len(got) != 2 || !(got[1].y > got[0].y) {
		t.Errorf("sub %v", got)
	}
}

func TestAlign(t *testing.T) {
	for _, c := range []struct {
		align string
		x     float64
	}{{"left", 0}, {"right", 400 - 24}, {"center", 188}} {
		r := lay(t, zero+`<p style="margin:0;text-align:`+c.align+`">abc</p>`, 400, nil)
		if got := r.texts(); len(got) != 1 || !near(got[0].x, c.x) {
			t.Errorf("%s: %v, want x %g", c.align, got, c.x)
		}
	}
	// justify spreads the free space over the spaces of every line but the last.
	r := lay(t, zero+`<p style="margin:0;width:80px;text-align:justify">a b c dddddd</p>`, 400, nil)
	for _, it := range r.page.Items {
		if it.Kind == KText && len(it.Glyphs) == 3 {
			if x := float64(it.Glyphs[2].X); !near(x, 72) {
				t.Errorf("justified c at %g, want 72", x)
			}
		}
	}
}

func TestLists(t *testing.T) {
	r := lay(t, zero+`<ol start=5><li>a<li value=9>b<li>c</ol><ol reversed><li>x<li>y</ol><ol style="list-style-type:upper-roman"><li>a<li>b<li>c<li>d</ol><ul><li>u<ul><li>v</ul></ul>`, 400, nil)
	var marks []string
	var shapes []Kind
	for _, it := range r.page.Items {
		if it.Kind == KText && it.X < 40 {
			marks = append(marks, runText(it))
			if !near(it.X+it.W, 40-8) {
				t.Errorf("marker %q ends at %g, want a space before 40", runText(it), it.X+it.W)
			}
		}
		if it.Kind == KDisc || it.Kind == KCircle || it.Kind == KSquare {
			shapes = append(shapes, it.Kind)
		}
	}
	if got := strings.Join(marks, " "); got != "5. 9. 10. 2. 1. I. II. III. IV." {
		t.Errorf("markers %q", got)
	}
	if len(shapes) != 2 || shapes[0] != KDisc || shapes[1] != KCircle {
		t.Errorf("shapes %v", shapes)
	}
	for _, c := range []struct {
		i    int
		ls   css.ListStyle
		want string
	}{{28, css.LowerAlpha, "ab"}, {1994, css.LowerRoman, "mcmxciv"}, {7, css.DecimalLeadingZero, "07"}, {-3, css.LowerAlpha, "-3"}} {
		if got := formatCounter(c.i, c.ls); got != c.want {
			t.Errorf("formatCounter(%d) = %q, want %q", c.i, got, c.want)
		}
	}
}

func TestTables(t *testing.T) {
	// Two columns, each as wide as its widest cell's text (8px glyphs),
	// plus 1px cell padding each side and 2px spacing.
	r := lay(t, zero+`<table id=t><tr><td id=a>aa<td id=b>bbbb<tr><td id=c>cccccc<td>d</table>`, 400, nil)
	tb := r.box(t, "t")
	if !near(tb.w, 2+50+2+34+2) {
		t.Errorf("table %g wide, want 90", tb.w)
	}
	geom(t, r.box(t, "a"), 2, 2, 50, 21.2)
	geom(t, r.box(t, "b"), 54, 2, 34, 21.2)
	geom(t, r.box(t, "c"), 2, 25.2, 50, 21.2)

	// Too wide: columns share the room above their minimums.
	r = lay(t, zero+`<table id=t style="border-spacing:0"><tr><td style="padding:0">aaaa aaaa aaaa aaaa<td style="padding:0">bb</table>`, 100, nil)
	if tb := r.box(t, "t"); !near(tb.w, 100) {
		t.Errorf("squeezed table %g wide, want 100", tb.w)
	}
	// A fixed width spreads the extra by max widths; colspan covers both.
	r = lay(t, zero+`<table id=t style="width:200px;border-spacing:0"><tr><td id=a style="padding:0">aa<td style="padding:0">aa<tr><td id=s colspan=2 style="padding:0">x</table>`, 400, nil)
	geom(t, r.box(t, "a"), 0, 0, 100, 19.2)
	geom(t, r.box(t, "s"), 0, 19.2, 200, 19.2)
	// Cells align middle by default; the row is as tall as its tallest cell.
	r = lay(t, zero+`<table style="border-spacing:0"><tr><td id=a style="padding:0">a<td style="padding:0">b<br>b<br>b</table>`, 400, nil)
	if a := r.box(t, "a"); !near(a.h, 3*19.2) {
		t.Errorf("cell %g tall", a.h)
	}
	if got := r.texts(); got[0].s != "a" || !near(got[0].y, 19.2+14.4) {
		t.Errorf("middle-aligned a %v", got[0])
	}
	// Stray content, thead before tbody, a caption on top.
	r = lay(t, zero+`<table id=t><caption id=cap>cap</caption><tbody><tr><td>body</tbody><thead><tr><td>head</thead></table>`, 400, nil)
	got := r.texts()
	if len(got) != 3 || got[0].s != "cap" || got[1].s != "head" || got[2].s != "body" {
		t.Errorf("table order %v", got)
	}
	if c, tb := r.box(t, "cap"), r.box(t, "t"); !near(c.y+c.h, tb.y) {
		t.Errorf("caption ends at %g, table starts at %g", c.y+c.h, tb.y)
	}
	// A colspan bomb stays capped.
	r = lay(t, `<table><tr><td colspan=99999>x<tr>`+strings.Repeat("<td colspan=64>y", 40)+`</table>`, 400, nil)
	if r.page.Height <= 0 {
		t.Error("colspan bomb")
	}
}

func TestImagesAndAtoms(t *testing.T) {
	pics := map[string]image.Image{"a.png": image.NewRGBA(image.Rect(0, 0, 40, 20))}
	calls := 0
	load := func(src string, max int) (image.Image, error) {
		calls++
		if im, ok := pics[src]; ok {
			return im, nil
		}
		return nil, errors.New("missing")
	}
	r := lay(t, zero+`<p id=p style="margin:0"><img id=i src=a.png>x<img src=a.png width=80><img src=a.png style="height:10px"><img src=none alt="no pic"><img src=none width=10 height=10></p>`, 400, load)
	var imgs []Item
	for _, it := range r.page.Items {
		if it.Kind == KImage {
			imgs = append(imgs, it)
		}
	}
	if len(imgs) != 3 {
		t.Fatalf("%d images", len(imgs))
	}
	if i := imgs[0]; !near(i.W, 40) || !near(i.H, 20) || !near(i.X, 0) {
		t.Errorf("intrinsic image %+v", i)
	}
	if i := imgs[1]; !near(i.W, 80) || !near(i.H, 40) {
		t.Errorf("width attr image %g×%g", i.W, i.H)
	}
	if i := imgs[2]; !near(i.W, 20) || !near(i.H, 10) {
		t.Errorf("css height image %g×%g", i.W, i.H)
	}
	// Images sit on the baseline: the tallest (40) sets it.
	if i := imgs[1]; !near(i.Y+i.H, imgs[0].Y+imgs[0].H) {
		t.Error("images not on one baseline")
	}
	found := false
	for _, s := range r.texts() {
		found = found || s.s == "no pic"
	}
	if !found {
		t.Errorf("no alt text in %v", r.texts())
	}
	// max-width: 100% shrinks an image to its line.
	r = lay(t, zero+`<div style="width:20px"><img src=a.png style="max-width:100%"></div>`, 400, load)
	for _, it := range r.page.Items {
		if it.Kind == KImage && (!near(it.W, 20) || !near(it.H, 10)) {
			t.Errorf("max-width image %g×%g", it.W, it.H)
		}
	}
	// The image count cap.
	calls = 0
	lay(t, strings.Repeat("<img src=a.png>", MaxImages+10), 400, load)
	if calls != MaxImages {
		t.Errorf("%d image loads, want %d", calls, MaxImages)
	}
	// inline-block shrinks to fit; checkboxes are 13px.
	r = lay(t, zero+`<p style="margin:0"><span id=s style="display:inline-block;padding:2px">abc</span><input type=checkbox checked></p>`, 400, nil)
	geom(t, r.box(t, "s"), 0, r.box(t, "s").y, 28, 19.2+4)
	boxes := 0
	for _, it := range r.page.Items {
		if it.Kind == KCheckbox && it.Checked && near(it.W, 13) {
			boxes++
		}
	}
	if boxes != 1 {
		t.Error("no checked checkbox")
	}
}

func TestInlineDecoration(t *testing.T) {
	r := lay(t, zero+`<p style="margin:0;width:48px"><a href="/x" style="background:red">aa bb cc</a> <u>u</u><s>s</s></p>`, 400, nil)
	if len(r.page.Links) != 1 || r.page.Links[0].Href != "/x" || len(r.page.Links[0].Rects) != 2 {
		t.Fatalf("links %+v", r.page.Links)
	}
	bg, lines := 0, 0
	for _, it := range r.page.Items {
		if it.Kind == KRect && it.Color.R == 255 && it.Color.G == 0 {
			bg++
		}
		if it.Kind == KRect && it.H >= 1 && it.H <= 2 && it.Color.A == 255 && it.Color.R == 0 {
			lines++
		}
	}
	if bg != 2 {
		t.Errorf("%d background fragments, want 2 (one per line)", bg)
	}
	if lines < 3 { // the link's underline on both lines, u's, s's line-through
		t.Errorf("%d decoration lines", lines)
	}
	r = lay(t, `<title>  The   page </title><body style="background:#123456">`, 400, nil)
	if r.page.Title != "The page" || r.page.Background != (css.Style{}).Color && r.page.Background.R != 0x12 {
		t.Errorf("title %q background %v", r.page.Title, r.page.Background)
	}
	for _, it := range r.page.Items {
		if it.Kind == KRect && it.Color.R == 0x12 {
			t.Error("body painted the canvas colour over itself")
		}
	}
}

func TestDisplayNoneAndHidden(t *testing.T) {
	r := lay(t, zero+`<p style="margin:0">a<span style="display:none">gone</span><span style="visibility:hidden">bb</span>c</p><script>x</script>`, 400, nil)
	got := r.texts()
	if len(got) != 2 || got[0].s != "a" || got[1].s != "c" || !near(got[1].x, 24) {
		t.Errorf("none and hidden %v", got)
	}
}

// TestSumiDocs lays out every doc in docs/ with the Go fonts at 1920 px,
// within a time and memory bound.
func TestSumiDocs(t *testing.T) {
	files, _ := filepath.Glob("../../../docs/*.md")
	if len(files) == 0 {
		t.Fatal("no docs")
	}
	set, err := font.Go()
	if err != nil {
		t.Fatal(err)
	}
	fonts := GoFonts(set, font.NewCache(1<<20))
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := html.Parse(strings.NewReader(md.String(string(src), md.Options{})))
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		start := time.Now()
		styles := css.Compute(doc, nil, css.Env{Media: css.Media{Width: 1920, Height: 1080}})
		p := Layout(doc, styles, Config{Width: 1920, Height: 1080, Fonts: fonts})
		took := time.Since(start)
		runtime.ReadMemStats(&b)
		alloc := b.TotalAlloc - a.TotalAlloc
		t.Logf("%s: %d items, %.0f px tall, %v, %.1f MB allocated", filepath.Base(f), len(p.Items), p.Height, took.Round(time.Millisecond), float64(alloc)/(1<<20))
		if took > 2*time.Second || alloc > 64<<20 {
			t.Errorf("%s: %v and %d bytes is over the bound", f, took, alloc)
		}
		if p.Height < 100 || len(p.Items) == 0 {
			t.Errorf("%s: an empty layout", f)
		}
		for _, it := range p.Items {
			if bad(it.X) || bad(it.Y) || bad(it.W) || bad(it.H) {
				t.Fatalf("%s: item %+v has a bad coordinate", f, it)
			}
		}
	}
}

func bad(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e9 }

func FuzzLayout(f *testing.F) {
	for _, s := range []string{
		"<p>a b c<br>d", "<table><tr><td colspan=3>x<td>y</table>", "<ul><li>a<ol><li>b</ol></ul>",
		"<pre>\ta\n b</pre>", `<div style="width:-5px;margin:-10px auto;padding:200%">x</div>`,
		`<span style="display:inline-block;width:50%">a<div>b</div></span>`, "<img src=x alt=y><input type=checkbox>",
		`<p style="font-size:0;line-height:0">x</p>`, `<div style="max-width:0;min-width:1e9px">z</div>`,
	} {
		f.Add(s, 300.0)
	}
	f.Fuzz(func(t *testing.T, src string, width float64) {
		if math.IsNaN(width) || width < 0 || width > 1e5 {
			return
		}
		r := lay(t, src, width, nil)
		for _, it := range r.page.Items {
			if bad(it.X) || bad(it.Y) || bad(it.W) || bad(it.H) {
				t.Fatalf("item %+v has a bad coordinate", it)
			}
		}
	})
}

// TestDeepNesting: nesting to the parser's depth limit stays fast. Each
// level's intrinsic widths are measured once, and measuring never lays
// boxes out, which once made 250 inline-blocks take a second.
func TestDeepNesting(t *testing.T) {
	for _, el := range []string{`<span style="display:inline-block">`, `<table><tr><td>`, `<div style="display:inline-block"><p>`, `<ul><li>`, `<b>`} {
		src := strings.Repeat(el+"x ", html.DefaultLimits.MaxDepth)
		start := time.Now()
		r := lay(t, src, 400, nil)
		if took := time.Since(start); took > time.Second {
			t.Errorf("%q nested: %v", el, took)
		}
		if len(r.texts()) == 0 {
			t.Errorf("%q nested: nothing laid out", el)
		}
	}
}

func TestRootImages(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, w, h int) {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/img/a.png", 3, 2)
	write("top.png", 1, 1)
	write("docs/big.png", 2000, 2000)
	if err := os.WriteFile(filepath.Join(dir, "docs/bad.png"), []byte("\x89PNG\r\n\x1a\nnot really"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	load := RootImages(r, "docs/page.md")
	for _, c := range []struct {
		src  string
		w    int
		fail bool
	}{
		{"img/a.png", 3, false},
		{"./img/a.png?v=2#x", 3, false},
		{"/top.png", 1, false},
		{"../top.png", 1, false},
		{"../../../../top.png", 1, false}, // clamps at the root, like a URL path
		{"http://example.com/a.png", 0, true},
		{"data:image/png;base64,AAAA", 0, true},
		{"//host/a.png", 0, true},
		{`img\a.png`, 0, true},
		{"missing.png", 0, true},
		{"bad.png", 0, true},
		{"big.png", 0, true}, // 4 MP: refused from its header
	} {
		img, err := load(c.src, MaxPagePixels)
		if c.fail != (err != nil) || err == nil && img.Bounds().Dx() != c.w {
			t.Errorf("%q: %v, %v", c.src, img, err)
		}
	}
	if _, err := load("img/a.png", 5); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("a 6-pixel image under a 5-pixel budget: %v", err)
	}
}
