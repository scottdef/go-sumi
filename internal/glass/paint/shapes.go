package paint

import (
	"image"
	"image/color"
	"math"

	"sumi/internal/glass/font"
	"sumi/internal/glass/layout"
)

// path builds an outline in screen px, y down, for the glyph rasterizer
// (which wants y up). Every polygon is made counter-clockwise on screen,
// so overlapping parts add up rather than cancel; holes are added the
// other way round with hole.
type path struct{ o font.Outline }

func (p *path) add(pts []font.Point, ccw bool) {
	if len(pts) < 3 {
		return
	}
	area := 0.0
	for i := range pts {
		a, b := pts[i], pts[(i+1)%len(pts)]
		area += a.X*b.Y - b.X*a.Y
	}
	if (area < 0) != ccw {
		for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
			pts[i], pts[j] = pts[j], pts[i]
		}
	}
	for i := range pts {
		a, b := pts[i], pts[(i+1)%len(pts)]
		p.o.Segs = append(p.o.Segs, font.Seg{P0: font.Point{X: a.X, Y: -a.Y}, P2: font.Point{X: b.X, Y: -b.Y}, Line: true})
	}
}

func (p *path) poly(pts ...font.Point) { p.add(pts, true) }
func (p *path) hole(pts ...font.Point) { p.add(pts, false) }

// stroke adds a polyline of width w, with square joints.
func (p *path) stroke(w float64, pts ...font.Point) {
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		dx, dy := b.X-a.X, b.Y-a.Y
		n := math.Hypot(dx, dy)
		if n == 0 {
			continue
		}
		// Extend each end by half the width so joints overlap.
		ex, ey := dx/n*w/2, dy/n*w/2
		nx, ny := -ey, ex
		a0 := font.Point{X: a.X - ex, Y: a.Y - ey}
		b0 := font.Point{X: b.X + ex, Y: b.Y + ey}
		p.poly(font.Point{X: a0.X + nx, Y: a0.Y + ny}, font.Point{X: b0.X + nx, Y: b0.Y + ny},
			font.Point{X: b0.X - nx, Y: b0.Y - ny}, font.Point{X: a0.X - nx, Y: a0.Y - ny})
	}
}

// circle adds a circle of eight quadratic arcs.
func (p *path) circle(cx, cy, r float64, ccw bool) {
	k := r / math.Cos(math.Pi/8)
	var segs []font.Seg
	for i := 0; i < 8; i++ {
		a0, a1 := float64(i)*math.Pi/4, float64(i+1)*math.Pi/4
		am := (a0 + a1) / 2
		pt := func(a, rr float64) font.Point { return font.Point{X: cx + rr*math.Cos(a), Y: -(cy + rr*math.Sin(a))} }
		segs = append(segs, font.Seg{P0: pt(a0, r), P1: pt(am, k), P2: pt(a1, r)})
	}
	// Angles grow clockwise on screen (y down), counter-clockwise in the
	// flipped outline; reverse for the other way.
	if !ccw {
		for i, j := 0, len(segs)-1; i < j; i, j = i+1, j-1 {
			segs[i], segs[j] = segs[j], segs[i]
		}
		for i := range segs {
			segs[i].P0, segs[i].P2 = segs[i].P2, segs[i].P0
		}
	}
	p.o.Segs = append(p.o.Segs, segs...)
}

// fillPath rasterizes p and composites c through it.
func (pt *Painter) fillPath(dst *image.RGBA, p *path, c color.RGBA) {
	if len(p.o.Segs) == 0 {
		return
	}
	o := p.o
	o.XMin, o.YMin, o.XMax, o.YMax = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, s := range o.Segs {
		pts := []font.Point{s.P0, s.P2, s.P1}
		if s.Line {
			pts = pts[:2]
		}
		for _, q := range pts {
			o.XMin, o.XMax = math.Min(o.XMin, q.X), math.Max(o.XMax, q.X)
			o.YMin, o.YMax = math.Min(o.YMin, q.Y), math.Max(o.YMax, q.Y)
		}
	}
	// Skip shapes wholly outside the strip before rasterizing.
	r := image.Rect(int(math.Floor(o.XMin)), int(math.Floor(-o.YMax)), int(math.Ceil(o.XMax)), int(math.Ceil(-o.YMin)))
	if !r.Overlaps(dst.Rect) {
		return
	}
	m := font.Rasterize(o, 1, 0, nil)
	pt.blend(dst, m.A, m.W, m.H, m.X, m.Y, c)
}

func pt(x, y float64) font.Point { return font.Point{X: x, Y: y} }

func (p *Painter) marker(dst *image.RGBA, it *layout.Item, sx, sy float64) {
	x, y, d := it.X-sx, it.Y-sy, it.W
	c := premul(it.Color)
	switch it.Kind {
	case layout.KSquare:
		p.fill(dst, snap(x, y, d, d), c)
	case layout.KDisc:
		var ph path
		ph.circle(x+d/2, y+d/2, d/2, true)
		p.fillPath(dst, &ph, c)
	case layout.KCircle:
		var ph path
		ph.circle(x+d/2, y+d/2, d/2, true)
		ph.circle(x+d/2, y+d/2, math.Max(0, d/2-math.Max(1, d/6)), false)
		p.fillPath(dst, &ph, c)
	}
}

var (
	checkBlue  = color.RGBA{0x00, 0x75, 0xff, 0xff}
	checkEdge  = color.RGBA{0x76, 0x76, 0x76, 0xff}
	white      = color.RGBA{0xff, 0xff, 0xff, 0xff}
	emojiGreen = color.RGBA{0x2d, 0xa4, 0x4e, 0xff}
)

// checkbox draws a 13px form checkbox the way browsers' defaults do:
// white with a grey edge, or blue with a white tick when checked.
func (p *Painter) checkbox(dst *image.RGBA, it *layout.Item, sx, sy float64) {
	r := snap(it.X-sx, it.Y-sy, it.W, it.H)
	if it.Checked {
		p.fill(dst, r, checkBlue)
	} else {
		p.fill(dst, r, checkEdge)
		p.fill(dst, r.Inset(1), white)
	}
	if it.Checked {
		w, h := float64(r.Dx()), float64(r.Dy())
		x, y := float64(r.Min.X), float64(r.Min.Y)
		var ph path
		ph.stroke(math.Max(1.5, w/7), pt(x+w*0.22, y+h*0.52), pt(x+w*0.42, y+h*0.72), pt(x+w*0.78, y+h*0.3))
		p.fillPath(dst, &ph, white)
	}
}

// symbol draws a character the Go fonts lack, in the box of the .notdef
// advance it was laid out with, and reports whether it knows it.
func (p *Painter) symbol(dst *image.RGBA, r rune, x, base, size, adv float64, c color.RGBA) bool {
	// u maps the unit square onto the glyph box: 0..1 across the advance,
	// 0..1 from the baseline up to 0.75 em.
	w, h := adv, 0.75*size
	u := func(fx, fy float64) font.Point { return pt(x+fx*w, base-fy*h) }
	thin := math.Max(1, size*0.08)
	var ph path
	switch r {
	case '✓', '✔':
		sw := thin
		if r == '✔' {
			sw *= 1.5
		}
		ph.stroke(sw, u(0.15, 0.42), u(0.4, 0.12), u(0.85, 0.85))
	case '✗', '✘':
		sw := thin
		if r == '✘' {
			sw *= 1.5
		}
		ph.stroke(sw, u(0.18, 0.1), u(0.82, 0.85))
		ph.stroke(sw, u(0.18, 0.85), u(0.82, 0.1))
	case '✅':
		var box path
		box.poly(u(0.05, -0.05), u(0.95, -0.05), u(0.95, 0.95), u(0.05, 0.95))
		p.fillPath(dst, &box, emojiGreen)
		ph.stroke(thin*1.4, u(0.22, 0.45), u(0.42, 0.2), u(0.78, 0.75))
		c = white
	case '☐', '☑', '☒':
		ph.poly(u(0.08, -0.05), u(0.92, -0.05), u(0.92, 0.9), u(0.08, 0.9))
		e := thin
		ph.hole(pt(x+0.08*w+e, base+0.05*h-e), pt(x+0.92*w-e, base+0.05*h-e), pt(x+0.92*w-e, base-0.9*h+e), pt(x+0.08*w+e, base-0.9*h+e))
		switch r {
		case '☑':
			ph.stroke(thin, u(0.25, 0.45), u(0.45, 0.2), u(0.78, 0.72))
		case '☒':
			ph.stroke(thin, u(0.25, 0.15), u(0.75, 0.7))
			ph.stroke(thin, u(0.25, 0.7), u(0.75, 0.15))
		}
	case '↳':
		ph.stroke(thin, u(0.2, 0.9), u(0.2, 0.3), u(0.7, 0.3))
		ph.poly(u(0.62, 0.52), u(0.95, 0.3), u(0.62, 0.08))
	case '↗':
		ph.stroke(thin, u(0.15, 0.08), u(0.75, 0.75))
		ph.poly(u(0.9, 0.9), u(0.42, 0.85), u(0.85, 0.42))
	default:
		return false
	}
	p.fillPath(dst, &ph, c)
	return true
}
