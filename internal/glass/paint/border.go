package paint

import (
	"image"
	"image/color"

	"sumi/internal/glass/css"
	"sumi/internal/glass/layout"
)

// shade darkens (k < 1) or lightens (k > 1) c, for the 3-D border styles.
func shade(c color.RGBA, k float64) color.RGBA {
	f := func(v uint8) uint8 {
		x := float64(v) * k
		if k > 1 {
			x = float64(v) + (float64(c.A)-float64(v))*(k-1)
		}
		if x > float64(c.A) {
			x = float64(c.A)
		}
		return uint8(x)
	}
	return color.RGBA{f(c.R), f(c.G), f(c.B), c.A}
}

// border draws a box's four borders inside its snapped border box. The
// top and bottom take the corners.
func (p *Painter) border(dst *image.RGBA, it *layout.Item, sx, sy float64) {
	r := snap(it.X-sx, it.Y-sy, it.W, it.H)
	var w [4]int
	for i, v := range it.Widths {
		if v > 0 {
			w[i] = max(1, round(v))
		}
	}
	// Sides as rectangles: top, right, bottom, left.
	sides := [4]image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w[0]),
		image.Rect(r.Max.X-w[1], r.Min.Y+w[0], r.Max.X, r.Max.Y-w[2]),
		image.Rect(r.Min.X, r.Max.Y-w[2], r.Max.X, r.Max.Y),
		image.Rect(r.Min.X, r.Min.Y+w[0], r.Min.X+w[3], r.Max.Y-w[2]),
	}
	for i, side := range sides {
		if w[i] == 0 || side.Empty() || !side.Overlaps(dst.Rect) {
			continue
		}
		c := premul(it.Colors[i])
		topLeft := i == 0 || i == 3
		horiz := i == 0 || i == 2
		switch it.Styles[i] {
		case css.BorderSolid:
			p.fill(dst, side, c)
		case css.BorderDashed, css.BorderDotted:
			p.dashes(dst, side, w[i], horiz, it.Styles[i] == css.BorderDotted, c)
		case css.BorderDouble:
			if w[i] < 3 {
				p.fill(dst, side, c)
				break
			}
			t := (w[i] + 1) / 3
			if horiz {
				p.fill(dst, image.Rect(side.Min.X, side.Min.Y, side.Max.X, side.Min.Y+t), c)
				p.fill(dst, image.Rect(side.Min.X, side.Max.Y-t, side.Max.X, side.Max.Y), c)
			} else {
				p.fill(dst, image.Rect(side.Min.X, side.Min.Y, side.Min.X+t, side.Max.Y), c)
				p.fill(dst, image.Rect(side.Max.X-t, side.Min.Y, side.Max.X, side.Max.Y), c)
			}
		case css.BorderInset, css.BorderOutset:
			dark := topLeft == (it.Styles[i] == css.BorderInset)
			p.fill(dst, side, pick(dark, shade(c, 0.6), shade(c, 1.35)))
		case css.BorderGroove, css.BorderRidge:
			// The outer half one shade, the inner half the other.
			outerDark := topLeft == (it.Styles[i] == css.BorderGroove)
			outer, inner := side, side
			h := max(1, w[i]/2)
			switch i {
			case 0:
				outer.Max.Y, inner.Min.Y = side.Min.Y+h, side.Min.Y+h
			case 1:
				outer.Min.X, inner.Max.X = side.Max.X-h, side.Max.X-h
			case 2:
				outer.Min.Y, inner.Max.Y = side.Max.Y-h, side.Max.Y-h
			case 3:
				outer.Max.X, inner.Min.X = side.Min.X+h, side.Min.X+h
			}
			p.fill(dst, outer, pick(outerDark, shade(c, 0.6), shade(c, 1.35)))
			p.fill(dst, inner, pick(!outerDark, shade(c, 0.6), shade(c, 1.35)))
		}
	}
}

func pick(b bool, x, y color.RGBA) color.RGBA {
	if b {
		return x
	}
	return y
}

// dashes draws a dashed (3w on, 3w off) or dotted (w on, w off) side.
// Dashes count from the side's own start, so they don't depend on the
// strip.
func (p *Painter) dashes(dst *image.RGBA, side image.Rectangle, w int, horiz, dotted bool, c color.RGBA) {
	on := 3 * w
	if dotted {
		on = w
	}
	n, skip := side.Dy(), dst.Rect.Min.Y-side.Min.Y
	if horiz {
		n, skip = side.Dx(), dst.Rect.Min.X-side.Min.X
	}
	// Start at the first dash that can reach the strip, and stop past it:
	// a side may be far longer than the strip.
	start := max(0, skip/(2*on)*(2*on))
	for s := start; s < n && s-start <= dst.Rect.Dx()+dst.Rect.Dy()+2*on; s += 2 * on {
		e := min(n, s+on)
		var r image.Rectangle
		if horiz {
			r = image.Rect(side.Min.X+s, side.Min.Y, side.Min.X+e, side.Max.Y)
		} else {
			r = image.Rect(side.Min.X, side.Min.Y+s, side.Max.X, side.Min.Y+e)
		}
		if r.Overlaps(dst.Rect) {
			p.fill(dst, r, c)
		}
	}
}
