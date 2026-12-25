package font

import "math"

// Point is a point in font units, y up.
type Point struct{ X, Y float64 }

// Seg is one outline segment: a line from P0 to P2 when Line, else a
// quadratic Bézier with control point P1.
type Seg struct {
	P0, P1, P2 Point
	Line       bool
}

// Outline is a glyph's contours as segments, and its bounding box.
type Outline struct {
	Segs                   []Seg
	XMin, YMin, XMax, YMax float64
}

// Limits on one glyph, so a hostile font can't make one costly.
const (
	maxPoints    = 1 << 14
	maxComposite = 8 // nesting depth
	maxParts     = 64
)

func (f *Font) glyphData(g GlyphID) string {
	i := int(g)
	if i >= f.numGlyphs {
		return ""
	}
	var a, b int
	if f.locLong {
		x, _ := be32(f.loca, 4*i)
		y, _ := be32(f.loca, 4*i+4)
		a, b = int(x), int(y)
	} else {
		a, b = 2*u16(f.loca, 2*i), 2*u16(f.loca, 2*i+2)
	}
	if a >= b || b > len(f.glyf) || a < 0 {
		return "" // an empty glyph (space) or a bad offset
	}
	return f.glyf[a:b]
}

// LoadOutline decodes glyph g. A malformed glyph gives an empty outline.
func (f *Font) LoadOutline(g GlyphID) Outline {
	var o Outline
	pts := 0
	parts := 0
	f.appendGlyph(&o, g, [6]float64{1, 0, 0, 1, 0, 0}, 0, &pts, &parts)
	o.bounds()
	return o
}

func (o *Outline) bounds() {
	if len(o.Segs) == 0 {
		return
	}
	o.XMin, o.YMin = math.Inf(1), math.Inf(1)
	o.XMax, o.YMax = math.Inf(-1), math.Inf(-1)
	for _, s := range o.Segs {
		for _, p := range [...]Point{s.P0, s.P1, s.P2} {
			o.XMin, o.XMax = math.Min(o.XMin, p.X), math.Max(o.XMax, p.X)
			o.YMin, o.YMax = math.Min(o.YMin, p.Y), math.Max(o.YMax, p.Y)
		}
	}
}

// appendGlyph adds g's segments, transformed by m (a, b, c, d, e, f:
// x' = a x + c y + e, y' = b x + d y + f), to o.
func (f *Font) appendGlyph(o *Outline, g GlyphID, m [6]float64, depth int, pts, parts *int) {
	b := f.glyphData(g)
	if len(b) < 10 {
		return
	}
	nc := i16(b, 0)
	if nc >= 0 {
		f.simple(o, b, nc, m, pts)
		return
	}
	if depth >= maxComposite {
		return
	}
	const (
		argWords   = 0x0001
		argsXY     = 0x0002
		haveScale  = 0x0008
		more       = 0x0020
		haveXY     = 0x0040
		have2x2    = 0x0080
		scaledOffs = 0x0800
	)
	i := 10
	for {
		*parts++
		if *parts > maxParts || i+4 > len(b) {
			return
		}
		flags := u16(b, i)
		comp := GlyphID(u16(b, i+2))
		i += 4
		var dx, dy float64
		if flags&argWords != 0 {
			dx, dy = float64(i16(b, i)), float64(i16(b, i+2))
			i += 4
		} else {
			if i+2 > len(b) {
				return
			}
			dx, dy = float64(int8(b[i])), float64(int8(b[i+1]))
			i += 2
		}
		a, bb, c, d := 1.0, 0.0, 0.0, 1.0
		f214 := func(at int) float64 { return float64(i16(b, at)) / 16384 }
		switch {
		case flags&haveScale != 0:
			a = f214(i)
			d = a
			i += 2
		case flags&haveXY != 0:
			a, d = f214(i), f214(i+2)
			i += 4
		case flags&have2x2 != 0:
			a, bb, c, d = f214(i), f214(i+2), f214(i+4), f214(i+6)
			i += 8
		}
		if i > len(b) {
			return
		}
		if flags&argsXY != 0 { // point matching (else) is rare; skipped
			if flags&scaledOffs != 0 {
				dx, dy = a*dx+c*dy, bb*dx+d*dy
			}
			// Compose: m ∘ (component transform).
			cm := [6]float64{
				m[0]*a + m[2]*bb, m[1]*a + m[3]*bb,
				m[0]*c + m[2]*d, m[1]*c + m[3]*d,
				m[0]*dx + m[2]*dy + m[4], m[1]*dx + m[3]*dy + m[5],
			}
			f.appendGlyph(o, comp, cm, depth+1, pts, parts)
		}
		if flags&more == 0 {
			return
		}
	}
}

func (f *Font) simple(o *Outline, b string, nc int, m [6]float64, pts *int) {
	if nc == 0 {
		return
	}
	ends := make([]int, nc)
	at := 10
	n := 0
	for i := range ends {
		e, ok := be16(b, at)
		if !ok {
			return
		}
		ends[i] = int(e)
		at += 2
		if i > 0 && ends[i] < ends[i-1] {
			return
		}
	}
	n = ends[nc-1] + 1
	*pts += n
	if *pts > maxPoints {
		return
	}
	ilen, ok := be16(b, at)
	if !ok {
		return
	}
	at += 2 + int(ilen) // skip instructions
	flags := make([]byte, n)
	for i := 0; i < n; {
		if at >= len(b) {
			return
		}
		fl := b[at]
		at++
		flags[i] = fl
		i++
		if fl&8 != 0 { // repeat
			if at >= len(b) {
				return
			}
			r := int(b[at])
			at++
			for ; r > 0 && i < n; r-- {
				flags[i] = fl
				i++
			}
		}
	}
	xs := make([]float64, n)
	ys := make([]float64, n)
	read := func(short, same byte, out []float64) bool {
		v := 0
		for i := 0; i < n; i++ {
			fl := flags[i]
			switch {
			case fl&short != 0:
				if at >= len(b) {
					return false
				}
				d := int(b[at])
				at++
				if fl&same == 0 {
					d = -d
				}
				v += d
			case fl&same == 0:
				d, ok := be16(b, at)
				if !ok {
					return false
				}
				at += 2
				v += int(int16(d))
			}
			out[i] = float64(v)
		}
		return true
	}
	if !read(2, 16, xs) || !read(4, 32, ys) {
		return
	}
	tr := func(i int) Point {
		x, y := xs[i], ys[i]
		return Point{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]}
	}
	start := 0
	for _, end := range ends {
		if end >= n || end < start {
			return
		}
		contour(o, start, end, func(i int) (Point, bool) { return tr(i), flags[i]&1 != 0 })
		start = end + 1
	}
}

// contour turns one TrueType contour (on- and off-curve points, with
// on-curve points implied between consecutive off-curve ones) into
// closed segments.
func contour(o *Outline, start, end int, at func(int) (Point, bool)) {
	k := end - start + 1
	if k < 2 {
		return
	}
	mid := func(a, b Point) Point { return Point{(a.X + b.X) / 2, (a.Y + b.Y) / 2} }
	// Start on an on-curve point: the first, the last, or the midpoint of
	// the first two off-curve ones.
	p0, on0 := at(start)
	var first Point
	first0 := 0
	if on0 {
		first = p0
		first0 = 1
	} else if pl, onl := at(end); onl {
		first = pl
	} else {
		first = mid(pl, p0)
	}
	cur := first
	var ctrl Point
	haveCtrl := false
	emit := func(p Point) {
		if haveCtrl {
			o.Segs = append(o.Segs, Seg{P0: cur, P1: ctrl, P2: p})
		} else if p != cur {
			o.Segs = append(o.Segs, Seg{P0: cur, P2: p, Line: true})
		}
		cur, haveCtrl = p, false
	}
	for j := first0; j < k; j++ {
		p, on := at(start + j)
		if on {
			emit(p)
			continue
		}
		if haveCtrl {
			emit(mid(ctrl, p))
		}
		ctrl, haveCtrl = p, true
	}
	emit(first)
}
