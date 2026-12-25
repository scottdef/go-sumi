// Package fb draws glass on a Linux framebuffer console (/dev/fbN), with
// keys from the console's terminal.
package fb

import (
	"errors"
	"fmt"
	"image"
)

// Field is where one colour channel sits in a pixel: Length bits from
// bit Offset, as the kernel's fb_bitfield says.
type Field struct{ Offset, Length uint32 }

// Format is a pixel layout: Bits per pixel, little-endian in memory.
type Format struct {
	Bits    int
	R, G, B Field
}

// The formats framebuffers commonly use.
var (
	XRGB8888 = Format{32, Field{16, 8}, Field{8, 8}, Field{0, 8}} // bytes B, G, R, X
	XBGR8888 = Format{32, Field{0, 8}, Field{8, 8}, Field{16, 8}} // bytes R, G, B, X
	RGB888   = Format{24, Field{16, 8}, Field{8, 8}, Field{0, 8}} // bytes B, G, R
	BGR888   = Format{24, Field{0, 8}, Field{8, 8}, Field{16, 8}} // bytes R, G, B
	RGB565   = Format{16, Field{11, 5}, Field{5, 6}, Field{0, 5}}
)

// Info is a framebuffer's geometry: the visible size, the bytes per
// line, the format, and the byte offset of the visible top left (which
// panning moves).
type Info struct {
	Width, Height int
	Stride        int
	Format        Format
	Offset        int
}

// MaxSide bounds a framebuffer's width and height.
const MaxSide = 16384

var errGeometry = errors.New("fb: bad geometry")

// check reports whether the visible area fits in size bytes of memory.
func (in Info) check(size int) error {
	f := in.Format
	if in.Width <= 0 || in.Height <= 0 || in.Width > MaxSide || in.Height > MaxSide {
		return fmt.Errorf("%w: %d×%d", errGeometry, in.Width, in.Height)
	}
	if f.Bits != 16 && f.Bits != 24 && f.Bits != 32 {
		return fmt.Errorf("fb: %d bits per pixel is not supported (16, 24 or 32)", f.Bits)
	}
	for _, c := range []Field{f.R, f.G, f.B} {
		if c.Length == 0 || c.Length > 8 || c.Offset+c.Length > uint32(f.Bits) {
			return fmt.Errorf("fb: colour field %+v doesn't fit %d bits", c, f.Bits)
		}
	}
	bpp := f.Bits / 8
	if in.Stride < in.Width*bpp || in.Stride > MaxSide*4 || in.Offset < 0 {
		return fmt.Errorf("%w: stride %d for %d px of %d bytes", errGeometry, in.Stride, in.Width, bpp)
	}
	if end := in.Offset + in.Stride*(in.Height-1) + in.Width*bpp; end > size {
		return fmt.Errorf("%w: %d bytes needed, %d mapped", errGeometry, end, size)
	}
	return nil
}

// Framebuffer is mapped framebuffer memory.
type Framebuffer struct {
	info  Info
	mem   []byte
	unmap func() error
}

// Info is the framebuffer's geometry.
func (f *Framebuffer) Info() Info { return f.info }

// Size is the visible area in pixels.
func (f *Framebuffer) Size() (int, int) { return f.info.Width, f.info.Height }

// Draw converts strip into the framebuffer's format, clipped to the
// visible area. Alpha is ignored: glass's strips are opaque.
func (f *Framebuffer) Draw(strip *image.RGBA) error {
	in := f.info
	r := strip.Rect.Intersect(image.Rect(0, 0, in.Width, in.Height))
	if r.Empty() {
		return nil
	}
	bpp := in.Format.Bits / 8
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := strip.Pix[strip.PixOffset(r.Min.X, y):strip.PixOffset(r.Max.X, y)]
		o := in.Offset + y*in.Stride + r.Min.X*bpp
		convert(f.mem[o:o+r.Dx()*bpp], src, in.Format)
	}
	return nil
}

// convert writes RGBA pixels as fm. The common formats have their own
// loops; every other layout goes through the general one, which gives
// the same bytes.
func convert(dst, src []byte, fm Format) {
	switch fm {
	case XRGB8888:
		for i, j := 0, 0; i+3 < len(src); i, j = i+4, j+4 {
			dst[j], dst[j+1], dst[j+2], dst[j+3] = src[i+2], src[i+1], src[i], 0
		}
	case XBGR8888:
		for i, j := 0, 0; i+3 < len(src); i, j = i+4, j+4 {
			dst[j], dst[j+1], dst[j+2], dst[j+3] = src[i], src[i+1], src[i+2], 0
		}
	case RGB565:
		for i, j := 0, 0; i+3 < len(src); i, j = i+4, j+2 {
			v := uint16(src[i]>>3)<<11 | uint16(src[i+1]>>2)<<5 | uint16(src[i+2]>>3)
			dst[j], dst[j+1] = byte(v), byte(v>>8)
		}
	default:
		convertAny(dst, src, fm)
	}
}

func convertAny(dst, src []byte, fm Format) {
	bpp := fm.Bits / 8
	for i, j := 0, 0; i+3 < len(src); i, j = i+4, j+bpp {
		v := pack(src[i], fm.R) | pack(src[i+1], fm.G) | pack(src[i+2], fm.B)
		for k := 0; k < bpp; k++ {
			dst[j+k] = byte(v >> (8 * k))
		}
	}
}

// pack keeps a channel's top Length bits at Offset.
func pack(c byte, f Field) uint32 { return uint32(c>>(8-f.Length)) << f.Offset }

// Close unmaps the framebuffer.
func (f *Framebuffer) Close() error {
	if f.unmap == nil {
		return nil
	}
	u := f.unmap
	f.unmap, f.mem = nil, nil
	return u()
}
