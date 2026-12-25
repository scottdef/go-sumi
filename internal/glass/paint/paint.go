// Package paint draws a laid-out page into image.RGBA strips: glass
// keeps one strip of the screen in memory at a time, never the frame.
//
// Every edge is rounded in page coordinates, never strip coordinates, so
// painting a frame strip by strip gives exactly the pixels of painting
// it whole.
package paint

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	"sumi/internal/glass/font"
	"sumi/internal/glass/layout"
)

// bucket is the height of the bands the display list is indexed by.
const bucket = 256

// Painter paints one page. Its index lets a strip visit only the items
// that reach it. A Painter is not safe for concurrent use: it keeps its
// scratch values, so painting a strip allocates next to nothing.
type Painter struct {
	page    *layout.Page
	buckets [][]int32
	bg      color.RGBA
	idx     []int32
	unis    map[color.RGBA]*image.Uniform
	alpha   image.Alpha
}

// uniform returns a reused source for c: storing a colour in a new
// image.Uniform boxes it, an allocation per rectangle and glyph.
func (p *Painter) uniform(c color.RGBA) *image.Uniform {
	u, ok := p.unis[c]
	if !ok {
		if p.unis == nil || len(p.unis) > 4096 {
			p.unis = map[color.RGBA]*image.Uniform{}
		}
		u = image.NewUniform(c)
		p.unis[c] = u
	}
	return u
}

// glyphFace is what paint needs of a text item's face: *font.Face.
type glyphFace interface {
	Glyph(g font.GlyphID, frac float64) font.Mask
}

// New indexes page for painting.
func New(page *layout.Page) *Painter {
	p := &Painter{page: page, bg: color.RGBA{255, 255, 255, 255}}
	if c := page.Background; c.A > 0 {
		// The canvas is opaque: a translucent background is laid over white.
		p.bg = over(p.bg, premul(c))
	}
	for i, it := range page.Items {
		y0, y1 := it.Y, it.Y+it.H
		if it.Kind == layout.KText {
			// Glyphs may reach past the line box: italics, accents.
			pad := it.H
			y0, y1 = y0-pad, y1+pad
		}
		if !(y1 > 0) || math.IsNaN(y0) || y0 > 1<<30 {
			continue
		}
		b0, b1 := int(math.Max(0, y0))/bucket, int(math.Min(1<<30, y1))/bucket
		for b := b0; b <= b1 && b-b0 < 1<<16; b++ {
			for len(p.buckets) <= b {
				p.buckets = append(p.buckets, nil)
			}
			p.buckets[b] = append(p.buckets[b], int32(i))
		}
	}
	return p
}

// Background is the canvas colour, opaque.
func (p *Painter) Background() color.RGBA { return p.bg }

// Paint draws the page into dst, whose bounds are a strip of the screen
// in screen pixels; the screen shows the page scrolled by (sx, sy).
func (p *Painter) Paint(dst *image.RGBA, sx, sy int) {
	clip := dst.Rect
	p.fill(dst, clip, p.bg)
	// Items reaching the strip, in paint order.
	py0, py1 := clip.Min.Y+sy, clip.Max.Y+sy
	if py1 <= 0 {
		return
	}
	idx := p.idx[:0]
	b0, b1 := max(0, py0)/bucket, (py1-1)/bucket
	for b := b0; b <= b1 && b < len(p.buckets); b++ {
		idx = append(idx, p.buckets[b]...)
	}
	if b1 > b0 {
		slices.Sort(idx)
	}
	p.idx = idx
	last := int32(-1)
	for _, i := range idx {
		if i == last {
			continue
		}
		last = i
		p.item(dst, &p.page.Items[i], float64(sx), float64(sy))
	}
}

func (p *Painter) item(dst *image.RGBA, it *layout.Item, sx, sy float64) {
	switch it.Kind {
	case layout.KRect:
		if it.Color.A > 0 {
			p.fill(dst, snap(it.X-sx, it.Y-sy, it.W, it.H), premul(it.Color))
		}
	case layout.KBorder:
		p.border(dst, it, sx, sy)
	case layout.KText:
		p.text(dst, it, sx, sy)
	case layout.KImage:
		drawImage(dst, snap(it.X-sx, it.Y-sy, it.W, it.H), it.Img)
	case layout.KDisc, layout.KCircle, layout.KSquare:
		p.marker(dst, it, sx, sy)
	case layout.KCheckbox:
		p.checkbox(dst, it, sx, sy)
	}
}

// snap rounds a rectangle's edges to the nearest pixel edge.
func snap(x, y, w, h float64) image.Rectangle {
	r := image.Rect(round(x), round(y), round(x+w), round(y+h))
	return r.Canon()
}

func round(v float64) int {
	if v > 1<<30 {
		return 1 << 30
	}
	if v < -(1 << 30) {
		return -(1 << 30)
	}
	return int(math.Floor(v + 0.5))
}

func premul(c color.NRGBA) color.RGBA {
	a := uint32(c.A)
	return color.RGBA{uint8(uint32(c.R) * a / 255), uint8(uint32(c.G) * a / 255), uint8(uint32(c.B) * a / 255), c.A}
}

// over composites premultiplied s over d.
func over(d, s color.RGBA) color.RGBA {
	k := 255 - uint32(s.A)
	return color.RGBA{
		uint8(uint32(s.R) + uint32(d.R)*k/255),
		uint8(uint32(s.G) + uint32(d.G)*k/255),
		uint8(uint32(s.B) + uint32(d.B)*k/255),
		uint8(uint32(s.A) + uint32(d.A)*k/255),
	}
}

// fill composites c over r, clipped to dst.
func (p *Painter) fill(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	r = r.Intersect(dst.Rect)
	if r.Empty() || c.A == 0 {
		return
	}
	op := draw.Over
	if c.A == 255 {
		op = draw.Src
	}
	draw.Draw(dst, r, p.uniform(c), image.Point{}, op)
}

// blend composites c through an 8-bit coverage mask whose top left is
// at (x, y) in dst.
func (p *Painter) blend(dst *image.RGBA, m []uint8, mw, mh, x, y int, c color.RGBA) {
	if mw <= 0 || mh <= 0 || c.A == 0 {
		return
	}
	r := image.Rect(x, y, x+mw, y+mh).Intersect(dst.Rect)
	if r.Empty() {
		return
	}
	p.alpha = image.Alpha{Pix: m, Stride: mw, Rect: image.Rect(x, y, x+mw, y+mh)}
	draw.DrawMask(dst, r, p.uniform(c), image.Point{}, &p.alpha, r.Min, draw.Over)
}

func (p *Painter) text(dst *image.RGBA, it *layout.Item, sx, sy float64) {
	fc, ok := it.Face.(glyphFace)
	if !ok {
		return
	}
	c := premul(it.Color)
	base := round(it.Baseline - sy)
	if base+int(it.H)+8 < dst.Rect.Min.Y-int(it.H) || base-int(2*it.H)-8 > dst.Rect.Max.Y {
		return
	}
	size := it.H
	if f, ok := it.Face.(*font.Face); ok {
		size = f.Size
	}
	for _, g := range it.Glyphs {
		x := it.X + float64(g.X) - sx
		ix := math.Floor(x)
		if ix > float64(dst.Rect.Max.X)+1 || ix < float64(dst.Rect.Min.X)-4*size-64 {
			continue
		}
		if g.G == 0 && g.R != 0 {
			if p.symbol(dst, g.R, x, float64(base), size, it.Face.GlyphAdvance(0), c) {
				continue
			}
		}
		m := fc.Glyph(g.G, x-ix)
		p.blend(dst, m.A, m.W, m.H, int(ix)+m.X, base+m.Y, c)
	}
}
