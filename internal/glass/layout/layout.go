package layout

import (
	"image"
	"math"
	"strings"

	"sumi/internal/glass/css"
	"sumi/internal/glass/html"
)

// Config is what a layout needs from its caller.
type Config struct {
	Width  float64 // the viewport, in px
	Height float64
	Fonts  Fonts
	// Image loads an <img src>, decoding at most maxPixels; nil shows alt
	// text for every image. RootImages is the usual one.
	Image func(src string, maxPixels int) (image.Image, error)
}

// Layout lays doc out at cfg.Width. styles comes from css.Compute.
func Layout(doc *html.Node, styles *css.Styles, cfg Config) *Page {
	p, _ := layoutTree(doc, styles, cfg)
	return p
}

func layoutTree(doc *html.Node, styles *css.Styles, cfg Config) (*Page, *box) {
	page := &Page{}
	if t := doc.Find("title"); t != nil {
		page.Title = strings.Join(strings.Fields(t.TextContent()), " ")
	}
	var root *html.Node
	for c := doc.FirstChild; c != nil; c = c.Next {
		if c.Type == html.Element {
			root = c
			break
		}
	}
	page.Width, page.Height = cfg.Width, 0
	if root == nil {
		return page, nil
	}
	bd := &builder{cfg: &cfg, styles: styles, page: page}
	boxes := bd.build(root, -1)
	if len(boxes) == 0 {
		return page, nil
	}
	rb := boxes[0]
	if !rb.isBlockLevel() {
		rb = &box{kind: bBlock, st: anonStyle(rb.st), kids: boxes, link: -1, baseline: -1}
	}
	fixBlocks(rb)
	l := &layouter{cfg: &cfg, page: page, faces: map[*css.Style]Face{}}
	rb.bfc = true
	l.block(rb, 0, cfg.Width, 0, margins{})

	// The canvas takes the root's background, or else the body's, and
	// that box then paints none of its own (CSS 2.1 §14.2).
	canvas := rb
	if rb.st.Background.A == 0 {
		for _, k := range rb.kids {
			if k.node != nil && k.node.Is("body") {
				canvas = k
			}
		}
	}
	page.Background = canvas.st.Background
	l.canvas = canvas
	l.paint(rb, &page.Items)

	// Links and extents from what was painted.
	for _, it := range page.Items {
		if it.Link >= 0 && it.Link < len(page.Links) && it.W > 0 {
			page.Links[it.Link].Rects = append(page.Links[it.Link].Rects, Rect{it.X, it.Y, it.W, it.H})
		}
		page.Width = math.Max(page.Width, it.X+it.W)
	}
	_, mb := vmargins(rb)
	page.Height = rb.y + rb.h + mb
	return page, rb
}

type layouter struct {
	cfg    *Config
	page   *Page
	faces  map[*css.Style]Face
	target *[]Item
	canvas *box

	unitBufs [][]unit
	lineBufs [][]lineItem
}

func (l *layouter) face(st *css.Style) Face {
	f, ok := l.faces[st]
	if !ok {
		f = l.cfg.Fonts.Face(st)
		l.faces[st] = f
	}
	return f
}

func (l *layouter) add(it Item) {
	if l.target != nil {
		*l.target = append(*l.target, it)
	}
}

// margins collects adjoining vertical margins: the largest positive plus
// the most negative (CSS 2.1 §8.3.1).
type margins struct{ pos, neg float64 }

func (m *margins) add(v float64) {
	if v > 0 {
		m.pos = math.Max(m.pos, v)
	} else {
		m.neg = math.Min(m.neg, v)
	}
}

func (m margins) sum() float64 { return m.pos + m.neg }

func (m margins) with(v float64) margins { m.add(v); return m }

type edges struct{ t, r, b, l float64 }

// boxEdges are b's borders and padding, percentages of cw.
func boxEdges(st *css.Style, cw float64) (border, pad edges) {
	border = edges{st.BorderWidth[0], st.BorderWidth[1], st.BorderWidth[2], st.BorderWidth[3]}
	pad = edges{st.Padding[0].Resolve(cw, 0), st.Padding[1].Resolve(cw, 0), st.Padding[2].Resolve(cw, 0), st.Padding[3].Resolve(cw, 0)}
	pad = edges{math.Max(0, pad.t), math.Max(0, pad.r), math.Max(0, pad.b), math.Max(0, pad.l)}
	return
}

// clampWidth applies min-width and max-width to a content width.
func clampWidth(st *css.Style, w, cw float64) float64 {
	if st.MaxWidth.Unit != css.None {
		w = math.Min(w, st.MaxWidth.Resolve(cw, w))
	}
	return math.Max(w, st.MinWidth.Resolve(cw, 0))
}

// block lays b out in normal flow: cx and cw are the containing block's
// content left and width, y the flow position and m the margins pending
// above it. It returns the flow position after b and the margins pending
// below it.
func (l *layouter) block(b *box, cx, cw, y float64, m margins) (float64, margins) {
	if b.kind == bTable {
		return l.table(b, cx, cw, y, m)
	}
	st := b.st
	b.items = b.items[:0]
	b.through, b.baseline = false, -1
	border, pad := boxEdges(st, cw)
	hEdges := border.l + border.r + pad.l + pad.r
	autoL, autoR := st.Margin[3].Unit == css.Auto, st.Margin[1].Unit == css.Auto
	ml, mr := st.Margin[3].Resolve(cw, 0), st.Margin[1].Resolve(cw, 0)
	var w float64
	switch {
	case b.fixed:
		w = b.fixedW
		ml, mr = 0, 0
	case st.Width.Unit == css.Auto:
		w = clampWidth(st, cw-ml-mr-hEdges, cw)
	default:
		w = clampWidth(st, st.Width.Resolve(cw, 0), cw)
	}
	w = math.Max(0, w)
	if !b.fixed && (autoL || autoR) && (st.Width.Unit != css.Auto || st.MaxWidth.Unit != css.None) {
		// Auto margins take the free space: both share it, one takes it.
		free := math.Max(0, cw-w-hEdges-ml-mr)
		switch {
		case autoL && autoR:
			ml += free / 2
		case autoL:
			ml += free
		}
	}
	b.x = cx + ml
	b.w = w + hEdges
	mt, mb := vmargins(b)
	if st.Margin[0].Unit == css.Percent {
		mt = st.Margin[0].Resolve(cw, 0)
	}
	if st.Margin[2].Unit == css.Percent {
		mb = st.Margin[2].Resolve(cw, 0)
	}
	m.add(mt)
	hAuto := st.Height.Unit != css.Px
	collapseTop := !b.bfc && border.t == 0 && pad.t == 0 && b.blockChildren
	collapseBot := !b.bfc && border.b == 0 && pad.b == 0 && hAuto && b.blockChildren
	ix, iw := b.x+border.l+pad.l, w

	var cy float64
	var cm margins
	placed := false
	if collapseTop {
		cy, cm = y, m
	} else {
		b.y = y + m.sum()
		placed = true
		cy = b.y + border.t + pad.t
	}
	start := cy
	if b.blockChildren {
		for _, k := range b.kids {
			ny, nm := l.block(k, ix, iw, cy, cm)
			if !placed && !k.through {
				b.y, placed = k.y, true
				start = b.y
			}
			if b.baseline < 0 && k.baseline >= 0 {
				b.baseline = k.baseline
			}
			cy, cm = ny, nm
		}
	} else {
		save := l.target
		l.target = &b.items
		h, f := l.inline(b, b.kids, ix, cy, iw, false)
		l.target = save
		b.baseline = f.first
		cy += h
	}
	if !placed {
		// Every child collapsed through.
		if collapseBot {
			b.y, b.h, b.through = y, 0, true
			return y, cm.with(mb)
		}
		b.y = y + cm.sum()
		cy, start, cm = b.y, b.y, margins{}
	}
	if collapseBot {
		b.h = cy - b.y
		return b.y + b.h, cm.with(mb)
	}
	cy += cm.sum()
	content := cy - start
	if !hAuto {
		content = math.Max(0, st.Height.V)
	}
	if b.blockChildren && content < 0 {
		content = 0
	}
	if !b.bfc && content == 0 && border.t+border.b+pad.t+pad.b == 0 && hAuto && !b.blockChildren {
		// An empty block: its margins collapse through it.
		b.y, b.h, b.through = y, 0, true
		return y, m.with(mb)
	}
	b.h = border.t + pad.t + content + pad.b + border.b
	return b.y + b.h, margins{}.with(mb)
}

// shrink is the shrink-to-fit border-box width of b in avail (CSS 2.1
// §10.3.5).
func (l *layouter) shrink(b *box, avail float64) float64 {
	mn, mx := l.intrinsic(b)
	return math.Min(math.Max(mn, avail), mx)
}

// intrinsic returns b's min-content and max-content border-box widths.
func (l *layouter) intrinsic(b *box) (float64, float64) {
	if b.measured {
		return b.minW, b.maxW
	}
	st := b.st
	border, pad := boxEdges(st, 0)
	he := border.l + border.r + pad.l + pad.r
	var mn, mx float64
	switch {
	case b.kind == bImage || b.kind == bCheckbox:
		w, _ := l.atomSize(b, 0, true)
		mn, mx = w, w
		he = 0
	case b.kind == bTable:
		cols := l.columns(b)
		mn, mx = cols.border(b, sum(cols.min)), cols.border(b, sum(cols.max))
		he = 0
	case st.Width.Unit == css.Px && !b.fixed:
		mn = clampWidth(st, st.Width.V, 0)
		mx = mn
	case b.blockChildren:
		for _, k := range b.kids {
			a, c := l.intrinsic(k)
			km := k.st.Margin[3].Resolve(0, 0) + k.st.Margin[1].Resolve(0, 0)
			mn, mx = math.Max(mn, a+km), math.Max(mx, c+km)
		}
	default:
		save := l.target
		l.target = nil
		_, f := l.inline(b, b.kids, 0, 0, 0, true)
		mn = f.maxLine
		_, f = l.inline(b, b.kids, 0, 0, math.Inf(1), true)
		mx = f.maxLine
		l.target = save
	}
	mx = math.Max(mn, mx)
	b.minW, b.maxW, b.measured = mn+he, mx+he, true
	return b.minW, b.maxW
}

// atomSize is the border-box size of an image or checkbox. Percentages
// of max-width resolve against avail, except while measuring.
func (l *layouter) atomSize(b *box, avail float64, measuring bool) (float64, float64) {
	st := b.st
	w, h := b.iw, b.ih
	ratio := 0.0
	if b.iw > 0 && b.ih > 0 {
		ratio = b.iw / b.ih
	}
	if b.kind == bImage {
		sw, sh := st.Width.Unit == css.Px, st.Height.Unit == css.Px
		switch {
		case sw && sh:
			w, h = st.Width.V, st.Height.V
		case sw:
			w = st.Width.V
			if ratio > 0 {
				h = w / ratio
			}
		case sh:
			h = st.Height.V
			if ratio > 0 {
				w = h * ratio
			}
		case st.Width.Unit == css.Percent && !measuring:
			w = st.Width.Resolve(avail, w)
			if ratio > 0 {
				h = w / ratio
			}
		}
		if st.MaxWidth.Unit == css.Px || st.MaxWidth.Unit == css.Percent && !measuring {
			if mw := st.MaxWidth.Resolve(avail, w); w > mw {
				w = mw
				if ratio > 0 {
					h = w / ratio
				}
			}
		}
	}
	border, pad := boxEdges(st, 0)
	return math.Max(0, w) + border.l + border.r + pad.l + pad.r, math.Max(0, h) + border.t + border.b + pad.t + pad.b
}

// atomPlace sizes an atomic inline at the origin, for its line to place.
func (l *layouter) atomPlace(b *box, avail float64, measuring bool) {
	switch b.kind {
	case bImage, bCheckbox:
		b.w, b.h = l.atomSize(b, avail, measuring)
		b.x, b.y = 0, 0
	case bInlineBlock:
		b.bfc = true
		st := b.st
		border, pad := boxEdges(st, avail)
		he := border.l + border.r + pad.l + pad.r
		ml, mr := st.Margin[3].Resolve(avail, 0), st.Margin[1].Resolve(avail, 0)
		if measuring {
			// Measuring needs only the width, and laying the box out
			// for every measure of every ancestor would cost depth³.
			if st.Width.Unit == css.Auto {
				b.w = l.shrink(b, avail-ml-mr)
			} else {
				b.w, _ = l.intrinsic(b)
			}
			b.h, b.x, b.y = 0, 0, 0
			return
		}
		if st.Width.Unit == css.Auto {
			a := avail - ml - mr
			if math.IsInf(avail, 1) {
				a = math.Inf(1)
			}
			b.fixed, b.fixedW = true, math.Max(0, l.shrink(b, a)-he)
		}
		save := l.target
		l.block(b, 0, avail, 0, margins{})
		l.target = save
		b.fixed = false
		translate(b, -b.x, 0)
	}
}

// atomEmit paints a placed atom at (x, y), its border box's top left.
func (l *layouter) atomEmit(b *box, x, y float64, link int) {
	switch b.kind {
	case bImage:
		border, pad := boxEdges(b.st, 0)
		l.decorate(b, x, y)
		ix, iy := x+border.l+pad.l, y+border.t+pad.t
		iw, ih := b.w-border.l-border.r-pad.l-pad.r, b.h-border.t-border.b-pad.t-pad.b
		if b.img != nil && !b.st.Hidden {
			l.add(Item{Kind: KImage, X: ix, Y: iy, W: iw, H: ih, Img: b.img, Link: link})
		} else if link >= 0 {
			l.add(Item{Kind: KRect, X: ix, Y: iy, W: iw, H: ih, Link: link})
		}
	case bCheckbox:
		if !b.st.Hidden {
			l.add(Item{Kind: KCheckbox, X: x, Y: y, W: b.w, H: b.h, Color: b.st.Color, Checked: b.check, Link: link})
		}
	case bInlineBlock:
		translate(b, x-b.x, y-b.y)
		if l.target != nil {
			l.paint(b, l.target)
		}
	}
}

// translate moves a laid-out subtree.
func translate(b *box, dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	b.x += dx
	b.y += dy
	if b.baseline >= 0 {
		b.baseline += dy
	}
	shiftItems(b.items, dx, dy)
	for _, k := range b.kids {
		translate(k, dx, dy)
	}
}

func shiftItems(items []Item, dx, dy float64) {
	for i := range items {
		items[i].X += dx
		items[i].Y += dy
		items[i].Baseline += dy
	}
}

// decorate paints b's background and borders at (x, y).
func (l *layouter) decorate(b *box, x, y float64) {
	st := b.st
	if st.Hidden || b.w <= 0 && b.h <= 0 {
		return
	}
	if st.Background.A > 0 && b != l.canvas {
		l.add(Item{Kind: KRect, X: x, Y: y, W: b.w, H: b.h, Color: st.Background, Link: -1})
	}
	if st.BorderWidth != [4]float64{} {
		l.add(Item{Kind: KBorder, X: x, Y: y, W: b.w, H: b.h, Widths: st.BorderWidth, Styles: st.BorderStyle, Colors: st.BorderColor, Link: -1})
	}
}

// paint appends b's display items to out in paint order: background and
// borders, list marker, its own lines, then its block-level children.
func (l *layouter) paint(b *box, out *[]Item) {
	save := l.target
	l.target = out
	if b.kind != bInline && b.kind != bText && !b.through {
		l.decorate(b, b.x, b.y)
	}
	if b.st.Display == css.ListItem && b.node != nil && !b.st.Hidden && b.st.ListStyle != css.ListNone {
		l.marker(b)
	}
	*out = append(*out, b.items...)
	if b.blockChildren || b.kind == bTable || b.kind == bRow {
		for _, k := range b.kids {
			l.paint(k, out)
		}
	}
	l.target = save
}

// marker paints a list item's marker outside its content box, on its
// first line.
func (l *layouter) marker(b *box) {
	st := b.st
	face := l.face(st)
	border, pad := boxEdges(st, 0)
	left := b.x + border.l + pad.l
	base := b.baseline
	if base < 0 {
		base = b.y + border.t + pad.t + face.Ascent()
	}
	if b.mark != "" {
		w := measure(face, b.mark)
		gap := measure(face, " ")
		x := left - gap - w
		var gs []Glyph
		gx := 0.0
		for _, r := range b.mark {
			g := face.Index(r)
			gs = append(gs, Glyph{G: g, X: float32(gx), R: r})
			gx += face.GlyphAdvance(g)
		}
		l.add(Item{Kind: KText, X: x, Y: base - face.Ascent(), W: w, H: face.Ascent() + face.Descent(), Baseline: base, Face: face, Glyphs: gs, Color: st.Color, Link: -1})
		return
	}
	// Shapes: about a third of an em, centred on the x-height.
	d := math.Max(3, math.Round(st.FontSize*0.35))
	k := map[css.ListStyle]Kind{css.Disc: KDisc, css.Circle: KCircle, css.Square: KSquare}[st.ListStyle]
	x := left - st.FontSize*0.5 - d
	y := base - st.FontSize*0.27 - d/2
	l.add(Item{Kind: k, X: math.Round(x), Y: math.Round(y), W: d, H: d, Color: st.Color, Link: -1})
}

func sum(v []float64) float64 {
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t
}
