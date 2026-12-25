package font

import "math"

// Mask is an 8-bit coverage mask: A[y*W+x] is how much of pixel (x, y)
// the shape covers, 0..255. Drawn at pen position (px, py) on the
// baseline, its top-left pixel goes at (px+X, py+Y).
type Mask struct {
	W, H int
	X, Y int
	A    []uint8
}

// MaxMaskSide bounds a mask's width and height, so one glyph at a huge
// size or with a hostile bounding box can't take much memory.
const MaxMaskSide = 1024

// rasterizer accumulates the signed area each line segment covers in a
// cell, then a running sum along each row gives exact coverage, as in
// Raph Levien's font-rs. It assumes the nonzero rule with contours that
// don't overlap, which is how fonts are drawn.
type rasterizer struct {
	w, h int
	acc  []float32 // (w+2) per row: lines may touch one cell past the edge
}

func (r *rasterizer) reset(w, h int) {
	r.w, r.h = w, h
	n := (w + 2) * h
	if cap(r.acc) < n {
		r.acc = make([]float32, n)
	}
	r.acc = r.acc[:n]
	clear(r.acc)
}

// line adds a line in pixel space, y down.
func (r *rasterizer) line(x0, y0, x1, y1 float64) {
	if y0 == y1 || math.IsNaN(x0+y0+x1+y1) {
		return
	}
	dir := float32(1)
	if y0 > y1 {
		dir = -1
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	h := float64(r.h)
	if y1 <= 0 || y0 >= h {
		return
	}
	dxdy := (x1 - x0) / (y1 - y0)
	if y0 < 0 {
		x0 -= y0 * dxdy
		y0 = 0
	}
	if y1 > h {
		y1 = h
	}
	stride := r.w + 2
	clampX := func(x float64) float64 { return math.Max(0, math.Min(float64(r.w), x)) }
	x := x0
	for y := int(y0); y < r.h && float64(y) < y1; y++ {
		row := r.acc[y*stride : (y+1)*stride]
		dy := math.Min(float64(y+1), y1) - math.Max(float64(y), y0)
		xnext := x + dxdy*dy
		d := float32(dy) * dir
		xa, xb := clampX(x), clampX(xnext)
		if xa > xb {
			xa, xb = xb, xa
		}
		xaf := math.Floor(xa)
		xai := int(xaf)
		xbc := math.Ceil(xb)
		xbi := int(xbc)
		if xbi <= xai+1 {
			// Within one column: the area right of the line's middle.
			m := float32(0.5*(xa+xb) - xaf)
			row[xai] += d - d*m
			row[xai+1] += d * m
		} else {
			s := 1 / (xb - xa)
			fa := xa - xaf
			a0 := float32(0.5 * s * (1 - fa) * (1 - fa))
			fb := xb - xbc + 1
			am := float32(0.5 * s * fb * fb)
			row[xai] += d * a0
			if xbi == xai+2 {
				row[xai+1] += d * (1 - a0 - am)
			} else {
				a1 := float32(s * (1.5 - fa))
				row[xai+1] += d * (a1 - a0)
				ds := d * float32(s)
				for xi := xai + 2; xi < xbi-1; xi++ {
					row[xi] += ds
				}
				a2 := a1 + float32(float64(xbi-xai-3)*s)
				row[xbi-1] += d * (1 - a2 - am)
			}
			row[xbi] += d * am
		}
		x = xnext
	}
}

// quad flattens a quadratic Bézier to within about 0.1 px.
func (r *rasterizer) quad(x0, y0, x1, y1, x2, y2 float64) {
	ddx, ddy := x0-2*x1+x2, y0-2*y1+y2
	dd := math.Hypot(ddx, ddy)
	// A quadratic strays from its chord by dd/4, and each of n equal
	// pieces by dd/(4 n²): n = sqrt(dd / (4 × 0.1 px)).
	n := int(math.Ceil(math.Sqrt(dd * 2.5)))
	if n < 1 {
		n = 1
	}
	if n > 64 {
		n = 64
	}
	px, py := x0, y0
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		qx := u*u*x0 + 2*u*t*x1 + t*t*x2
		qy := u*u*y0 + 2*u*t*y1 + t*t*y2
		r.line(px, py, qx, qy)
		px, py = qx, qy
	}
}

// mask turns the accumulated area into coverage.
func (r *rasterizer) mask(out []uint8) {
	stride := r.w + 2
	for y := 0; y < r.h; y++ {
		var a float32
		row := r.acc[y*stride : (y+1)*stride]
		o := out[y*r.w : (y+1)*r.w]
		for x := range o {
			a += row[x]
			c := a
			if c < 0 {
				c = -c
			}
			if c > 1 {
				c = 1
			}
			o[x] = uint8(c*255 + 0.5)
		}
	}
}

// Rasterize draws an outline at scale px per font unit, with the pen
// offset dx px to the right (for subpixel positioning). It returns an
// empty mask for an empty outline.
func Rasterize(o Outline, scale, dx float64, r *rasterizer) Mask {
	if len(o.Segs) == 0 || !(scale > 0) {
		return Mask{}
	}
	if r == nil {
		r = &rasterizer{}
	}
	// Pixel bounds, y down from the baseline.
	x0 := math.Floor(o.XMin*scale + dx)
	x1 := math.Ceil(o.XMax*scale + dx)
	y0 := math.Floor(-o.YMax * scale)
	y1 := math.Ceil(-o.YMin * scale)
	if math.IsInf(x0, 0) || math.IsNaN(x0+x1+y0+y1) {
		return Mask{}
	}
	w := int(math.Min(x1-x0, MaxMaskSide))
	h := int(math.Min(y1-y0, MaxMaskSide))
	if w <= 0 || h <= 0 {
		return Mask{}
	}
	r.reset(w, h)
	tx := func(p Point) (float64, float64) { return p.X*scale + dx - x0, -p.Y*scale - y0 }
	for _, s := range o.Segs {
		ax, ay := tx(s.P0)
		bx, by := tx(s.P2)
		if s.Line {
			r.line(ax, ay, bx, by)
			continue
		}
		cx, cy := tx(s.P1)
		r.quad(ax, ay, cx, cy, bx, by)
	}
	m := Mask{W: w, H: h, X: int(x0), Y: int(y0), A: make([]uint8, w*h)}
	r.mask(m.A)
	return m
}
