// Package layout turns a styled document into positioned boxes and a
// display list for glass to paint: block flow with margin collapsing,
// inline flow with line breaking, lists, tables, images and links.
//
// Lengths are CSS px, which glass paints one to one onto device pixels.
// There is no float, positioning, flex or grid: those lay out as normal
// flow, which keeps documents readable if not pixel-identical.
package layout

import (
	"image"
	"image/color"

	"sumi/internal/glass/css"
	"sumi/internal/glass/font"
)

// Face is what layout needs from a font at one size. *font.Face is one;
// tests use a fixed-metric fake.
type Face interface {
	Index(r rune) font.GlyphID
	GlyphAdvance(g font.GlyphID) float64
	Kern(a, b font.GlyphID) float64
	Ascent() float64
	Descent() float64
}

// Fonts picks the face for a computed style.
type Fonts interface {
	Face(st *css.Style) Face
}

// Kind says what an Item draws.
type Kind uint8

const (
	KRect   Kind = iota // a filled rectangle: backgrounds, decoration lines
	KBorder             // a box's four borders
	KText               // a run of glyphs on one baseline
	KImage              // an image scaled into the rectangle
	KDisc               // list markers drawn as shapes
	KCircle
	KSquare
	KCheckbox
)

// Glyph is one positioned glyph of a text run, X relative to the run.
type Glyph struct {
	G font.GlyphID
	X float32
	R rune // the character, so paint can draw what the font lacks
}

// Item is one thing to paint. X, Y, W, H bound it on the page.
type Item struct {
	Kind       Kind
	X, Y, W, H float64
	Color      color.NRGBA

	// KText
	Face     Face
	Glyphs   []Glyph
	Baseline float64

	// KBorder
	Widths [4]float64
	Styles [4]css.BorderStyle
	Colors [4]color.NRGBA

	// KImage
	Img image.Image

	// KCheckbox
	Checked bool

	Link int // index into Page.Links, or -1
}

// Link is one hyperlink and where it sits on the page.
type Link struct {
	Href  string
	Rects []Rect
}

// Rect is an axis-aligned rectangle.
type Rect struct{ X, Y, W, H float64 }

// Page is a laid-out document.
type Page struct {
	Items      []Item // in paint order
	Links      []Link
	Width      float64 // the widest extent, at least the viewport
	Height     float64
	Background color.NRGBA // the canvas, from the root or body (CSS 2.1 §14.2)
	Title      string
}
