package paint

import (
	"image"
	"image/color"
	"image/draw"
)

// drawImage scales img into r (screen px), clipped to dst. Each target
// pixel averages up to 4×4 source samples, enough that a picture shrunk
// to a quarter doesn't shimmer; one the same size is copied.
func drawImage(dst *image.RGBA, r image.Rectangle, img image.Image) {
	if img == nil || r.Empty() {
		return
	}
	clip := r.Intersect(dst.Rect)
	if clip.Empty() {
		return
	}
	sb := img.Bounds()
	if sb.Dx() == r.Dx() && sb.Dy() == r.Dy() {
		draw.Draw(dst, clip, img, sb.Min.Add(clip.Min.Sub(r.Min)), draw.Over)
		return
	}
	sw, sh := float64(sb.Dx()), float64(sb.Dy())
	dw, dh := float64(r.Dx()), float64(r.Dy())
	nx := min(4, max(1, int(sw/dw+0.999)))
	ny := min(4, max(1, int(sh/dh+0.999)))
	at := sampler(img)
	for y := clip.Min.Y; y < clip.Max.Y; y++ {
		row := dst.Pix[dst.PixOffset(clip.Min.X, y):]
		for x := clip.Min.X; x < clip.Max.X; x++ {
			var tr, tg, tb, ta uint32
			for j := 0; j < ny; j++ {
				fy := (float64(y-r.Min.Y) + (float64(j)+0.5)/float64(ny)) * sh / dh
				syi := sb.Min.Y + min(int(fy), sb.Dy()-1)
				for i := 0; i < nx; i++ {
					fx := (float64(x-r.Min.X) + (float64(i)+0.5)/float64(nx)) * sw / dw
					sxi := sb.Min.X + min(int(fx), sb.Dx()-1)
					c := at(sxi, syi)
					tr, tg, tb, ta = tr+uint32(c.R), tg+uint32(c.G), tb+uint32(c.B), ta+uint32(c.A)
				}
			}
			n := uint32(nx * ny)
			s := color.RGBA{uint8(tr / n), uint8(tg / n), uint8(tb / n), uint8(ta / n)}
			o := row[(x-clip.Min.X)*4:]
			d := color.RGBA{o[0], o[1], o[2], o[3]}
			if s.A != 255 {
				s = over(d, s)
			}
			o[0], o[1], o[2], o[3] = s.R, s.G, s.B, s.A
		}
	}
}

// sampler returns a fast premultiplied pixel reader for img's type.
func sampler(img image.Image) func(x, y int) color.RGBA {
	switch m := img.(type) {
	case *image.RGBA:
		return m.RGBAAt
	case *image.NRGBA:
		return func(x, y int) color.RGBA { return premul(m.NRGBAAt(x, y)) }
	case *image.Gray:
		return func(x, y int) color.RGBA { v := m.GrayAt(x, y).Y; return color.RGBA{v, v, v, 255} }
	case *image.Paletted:
		pal := make([]color.RGBA, len(m.Palette))
		for i, c := range m.Palette {
			r, g, b, a := c.RGBA()
			pal[i] = color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
		}
		return func(x, y int) color.RGBA {
			i := m.ColorIndexAt(x, y)
			if int(i) < len(pal) {
				return pal[i]
			}
			return color.RGBA{}
		}
	}
	return func(x, y int) color.RGBA {
		r, g, b, a := img.At(x, y).RGBA()
		return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	}
}
