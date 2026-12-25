package layout

import (
	"image"
	"strconv"
	"strings"
	"unicode"

	"sumi/internal/glass/css"
	"sumi/internal/glass/html"
)

type boxKind uint8

const (
	bBlock       boxKind = iota // a block container: block children or lines
	bInline                     // an inline box: its children flow in lines
	bText                       // a run of text
	bBreak                      // <br>
	bImage                      // a replaced image
	bCheckbox                   // <input type=checkbox>
	bInlineBlock                // an atomic inline laid out as a block
	bTable
	bRow
	bCell
	bCaption
)

type box struct {
	kind  boxKind
	node  *html.Node
	st    *css.Style
	kids  []*box
	text  string
	img   image.Image
	iw    float64 // intrinsic or specified size of a replaced box
	ih    float64
	link  int    // -1, or the Page.Links index of an enclosing <a href>
	colsp int    // table cells: colspan
	mark  string // list items: the marker text ("1."), "" for shapes
	check bool

	// Results, set by layout, border box in page px.
	x, y, w, h    float64
	baseline      float64 // first line's baseline on the page, or -1
	minW, maxW    float64 // intrinsic border-box widths, once measured
	measured      bool
	anon          bool // an anonymous block wrapping inline content
	blockChildren bool
	through       bool    // an empty block its margins collapsed through
	fixedW        float64 // a content width imposed by a table, when fixed
	fixed         bool
	bfc           bool   // a formatting-context root: no margin collapsing through it
	items         []Item // this box's lines, painted after its background
}

func (b *box) isBlockLevel() bool {
	switch b.kind {
	case bBlock, bTable, bRow, bCell, bCaption:
		return true
	}
	return false
}

// builder makes the box tree.
type builder struct {
	cfg    *Config
	styles *css.Styles
	page   *Page
	images int
	pixels int
}

// anonStyle is the style of an anonymous block: the parent's inherited
// properties and initial everything else.
func anonStyle(p *css.Style) *css.Style {
	s := *p
	s.Display = css.Block
	s.Margin, s.Padding = [4]css.Length{}, [4]css.Length{}
	s.BorderWidth = [4]float64{}
	s.BorderStyle = [4]css.BorderStyle{}
	s.Background.A = 0
	s.Width = css.Length{Unit: css.Auto}
	s.Height = css.Length{Unit: css.Auto}
	s.MinWidth = css.Length{}
	s.MaxWidth = css.Length{Unit: css.None}
	return &s
}

func (bd *builder) build(n *html.Node, link int) []*box {
	switch n.Type {
	case html.Text:
		st := bd.styles.Of(n)
		return []*box{{kind: bText, node: n, st: st, text: n.Data, link: link}}
	case html.Element:
	default:
		return nil
	}
	st := bd.styles.Of(n)
	if st.Display == css.DisplayNone {
		return nil
	}
	b := &box{node: n, st: st, link: link, baseline: -1}
	if n.Is("a") {
		if href, ok := n.Get("href"); ok {
			bd.page.Links = append(bd.page.Links, Link{Href: href})
			b.link = len(bd.page.Links) - 1
		}
	}
	switch {
	case n.Is("br"):
		b.kind = bBreak
		return []*box{b}
	case n.Is("img"):
		return bd.image(b)
	case n.Is("input"):
		typ, _ := n.Get("type")
		switch strings.ToLower(typ) {
		case "checkbox", "radio":
			b.kind = bCheckbox
			_, b.check = n.Get("checked")
			b.iw, b.ih = 13, 13
			return []*box{b}
		case "hidden":
			return nil
		}
		v, _ := n.Get("value")
		if v == "" {
			v, _ = n.Get("placeholder")
		}
		b.kind = bInline
		b.kids = []*box{{kind: bText, node: n, st: st, text: v, link: b.link}}
		return []*box{b}
	case n.Is("svg", "video", "audio", "canvas", "iframe", "object", "embed", "template", "select"):
		// Nothing glass can draw; select shows its first chosen option.
		if n.Is("select") {
			if o := firstOption(n); o != nil {
				return []*box{{kind: bText, node: n, st: st, text: o.TextContent(), link: link}}
			}
		}
		return nil
	}
	for c := n.FirstChild; c != nil; c = c.Next {
		b.kids = append(b.kids, bd.build(c, b.link)...)
	}
	switch st.Display {
	case css.Inline:
		b.kind = bInline
		// An inline holding blocks becomes a block (CSS 2.1 §9.2.1.1 splits
		// it; treating it as a block keeps the content in order).
		for _, k := range b.kids {
			if k.isBlockLevel() {
				b.kind = bBlock
				break
			}
		}
	case css.InlineBlock:
		b.kind = bInlineBlock
	case css.Table:
		b.kind = bTable
		bd.fixTable(b)
	case css.TableRowGroup, css.TableHeaderGroup, css.TableFooterGroup:
		b.kind = bBlock // fixTable flattens these into the table
	case css.TableRow:
		b.kind = bRow
	case css.TableCell:
		b.kind = bCell
		b.colsp = 1
		if v, ok := n.Get("colspan"); ok {
			if k, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && k > 1 {
				b.colsp = min(k, 64)
			}
		}
	case css.TableCaption:
		b.kind = bCaption
	case css.TableColumn, css.TableColumnGroup:
		return nil
	default:
		b.kind = bBlock
	}
	if st.Display == css.ListItem {
		b.mark = bd.marker(n, st)
	}
	return []*box{b}
}

func firstOption(n *html.Node) *html.Node {
	var first, chosen *html.Node
	var walk func(*html.Node)
	walk = func(m *html.Node) {
		if m.Is("option") {
			if first == nil {
				first = m
			}
			if _, ok := m.Get("selected"); ok && chosen == nil {
				chosen = m
			}
		}
		for c := m.FirstChild; c != nil; c = c.Next {
			walk(c)
		}
	}
	walk(n)
	if chosen != nil {
		return chosen
	}
	return first
}

// Caps on images, so one page can't make glass decode gigapixels.
// A decoded image costs up to 4 bytes a pixel for as long as the page is
// shown, against glass's 24 MiB peak: one full-HD picture per image and
// about one and a half per page.
const (
	MaxImagePixels = 1 << 21
	MaxPagePixels  = 3 << 20
	MaxImages      = 256
)

func (bd *builder) image(b *box) []*box {
	b.kind = bImage
	n := b.node
	src, _ := n.Get("src")
	alt, _ := n.Get("alt")
	var img image.Image
	if bd.cfg.Image != nil && src != "" && bd.images < MaxImages {
		bd.images++
		if im, err := bd.cfg.Image(src, MaxPagePixels-bd.pixels); err == nil && im != nil {
			r := im.Bounds()
			px := r.Dx() * r.Dy()
			if px > 0 && px <= MaxImagePixels && bd.pixels+px <= MaxPagePixels {
				bd.pixels += px
				img = im
			}
		}
	}
	attr := func(k string) float64 {
		v, ok := n.Get(k)
		if !ok {
			return 0
		}
		f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "px"), 64)
		if err != nil || f <= 0 {
			return 0
		}
		return min(f, 1<<14)
	}
	w, h := attr("width"), attr("height")
	if img == nil {
		if w == 0 && h == 0 || alt != "" {
			// No picture: its alt text stands in, as text.
			if alt == "" {
				return nil
			}
			return []*box{{kind: bText, node: n, st: b.st, text: alt, link: b.link}}
		}
	} else {
		r := img.Bounds()
		iw, ih := float64(r.Dx()), float64(r.Dy())
		switch {
		case w == 0 && h == 0:
			w, h = iw, ih
		case w == 0:
			w = h * iw / ih
		case h == 0:
			h = w * ih / iw
		}
		b.img = img
	}
	b.iw, b.ih = w, h
	return []*box{b}
}

// marker returns a list item's marker text, or "" when it is a shape.
func (bd *builder) marker(n *html.Node, st *css.Style) string {
	switch st.ListStyle {
	case css.Disc, css.Circle, css.Square, css.ListNone:
		return ""
	}
	return formatCounter(listIndex(n), st.ListStyle) + "."
}

// listIndex is li's ordinal in its list, honoring <ol start> and <li value>.
func listIndex(li *html.Node) int {
	idx, step := 1, 1
	p := li.Parent
	if p != nil && p.Is("ol") {
		if v, ok := p.Get("start"); ok {
			if k, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				idx = k
			}
		}
		if _, ok := p.Get("reversed"); ok {
			step = -1
			n := 0
			for c := p.FirstChild; c != nil; c = c.Next {
				if c.Is("li") {
					n++
				}
			}
			if _, ok := p.Get("start"); !ok {
				idx = n
			}
		}
	}
	if p == nil {
		return idx
	}
	for c := p.FirstChild; c != nil && c != li; c = c.Next {
		if c.Is("li") {
			if v, ok := c.Get("value"); ok {
				if k, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					idx = k
				}
			}
			idx += step
		}
	}
	if v, ok := li.Get("value"); ok {
		if k, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			idx = k
		}
	}
	return idx
}

func formatCounter(i int, ls css.ListStyle) string {
	switch ls {
	case css.DecimalLeadingZero:
		if i >= 0 && i < 10 {
			return "0" + strconv.Itoa(i)
		}
	case css.LowerAlpha, css.UpperAlpha:
		if i > 0 {
			var s []byte
			for k := i; k > 0; k = (k - 1) / 26 {
				s = append([]byte{byte('a' + (k-1)%26)}, s...)
			}
			if ls == css.UpperAlpha {
				return strings.ToUpper(string(s))
			}
			return string(s)
		}
	case css.LowerRoman, css.UpperRoman:
		if i > 0 && i < 4000 {
			r := roman(i)
			if ls == css.LowerRoman {
				return strings.ToLower(r)
			}
			return r
		}
	}
	return strconv.Itoa(i)
}

func roman(n int) string {
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}

// fixTable flattens row groups into the table (header rows first, footer
// rows last) and wraps stray content, so layout sees caption*, row*.
func (bd *builder) fixTable(t *box) {
	var caps, head, body, foot []*box
	var addRows func(dst *[]*box, kids []*box)
	addRows = func(dst *[]*box, kids []*box) {
		for _, k := range kids {
			switch {
			case k.kind == bRow:
				fixRow(k)
				*dst = append(*dst, k)
			case k.kind == bCell:
				// A cell outside a row gets one.
				r := &box{kind: bRow, st: anonStyle(t.st), kids: []*box{k}, link: -1, baseline: -1}
				*dst = append(*dst, r)
			case k.kind == bText && strings.TrimSpace(k.text) == "":
			case k.node != nil && k.st.Display == css.TableHeaderGroup:
				addRows(&head, k.kids)
			case k.node != nil && k.st.Display == css.TableFooterGroup:
				addRows(&foot, k.kids)
			case k.node != nil && k.st.Display == css.TableRowGroup:
				addRows(&body, k.kids)
			case k.kind == bCaption:
				caps = append(caps, k)
			default:
				// Other content in a table: a one-cell row of its own.
				c := &box{kind: bCell, st: anonStyle(t.st), kids: []*box{k}, colsp: 1, link: -1, baseline: -1}
				*dst = append(*dst, &box{kind: bRow, st: anonStyle(t.st), kids: []*box{c}, link: -1, baseline: -1})
			}
		}
	}
	addRows(&body, t.kids)
	t.kids = append(append(append(caps, head...), body...), foot...)
}

func fixRow(r *box) {
	var cells []*box
	for _, k := range r.kids {
		switch {
		case k.kind == bCell:
			cells = append(cells, k)
		case k.kind == bText && strings.TrimSpace(k.text) == "":
		default:
			cells = append(cells, &box{kind: bCell, st: anonStyle(r.st), kids: []*box{k}, colsp: 1, link: -1, baseline: -1})
		}
	}
	r.kids = cells
}

// fixBlocks wraps runs of inline-level children of every block container
// into anonymous blocks when the container also has block children.
func fixBlocks(b *box) {
	for _, k := range b.kids {
		fixBlocks(k)
	}
	if b.kind != bBlock && b.kind != bCell && b.kind != bCaption && b.kind != bInlineBlock {
		return
	}
	hasBlock := false
	for _, k := range b.kids {
		if k.isBlockLevel() {
			hasBlock = true
			break
		}
	}
	b.blockChildren = hasBlock
	if !hasBlock {
		return
	}
	var out, run []*box
	flush := func() {
		if len(run) == 0 {
			return
		}
		blank := true
		for _, k := range run {
			if k.kind != bText || strings.TrimFunc(k.text, unicode.IsSpace) != "" || k.st.WhiteSpace == css.WSPre || k.st.WhiteSpace == css.WSPreWrap {
				blank = false
				break
			}
		}
		if !blank {
			out = append(out, &box{kind: bBlock, st: anonStyle(b.st), kids: run, anon: true, link: -1, baseline: -1})
		}
		run = nil
	}
	for _, k := range b.kids {
		if k.isBlockLevel() {
			flush()
			out = append(out, k)
		} else {
			run = append(run, k)
		}
	}
	flush()
	b.kids = out
}
