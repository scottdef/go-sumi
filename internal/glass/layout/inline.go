package layout

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"sumi/internal/glass/css"
	"sumi/internal/glass/font"
)

type unitKind uint8

const (
	uWord unitKind = iota
	uSpace
	uNewline // a preserved newline: a forced break
	uOpen    // an inline box starts: its left margin, border and padding
	uClose   // an inline box ends: its right edges
	uAtom    // an image, checkbox or inline-block
	uBreak   // <br>
)

type unit struct {
	kind        unitKind
	b           *box
	st          *css.Style
	face        Face
	text        string
	w           float64
	shift       float64 // baseline shift from enclosing vertical-align, + is down
	link        int
	collapsible bool // a collapsible space, dropped at the start and end of a line
	cont        bool // an inline box reopened on a later line: no left edge
	glue        bool // a word right after a word or an atom: no break between them
	wrap        bool // a line may break before this unit
	tab         bool // a preserved run holding tabs: its width depends on x
}

func collapses(ws css.WhiteSpace) bool {
	return ws == css.WSNormal || ws == css.WSNoWrap || ws == css.WSPreLine
}

func wraps(ws css.WhiteSpace) bool { return ws != css.WSNoWrap && ws != css.WSPre }

// units flattens a block's inline content into units, collapsing white
// space across element boundaries as CSS Text §4.1 says.
func (l *layouter) units(kids []*box, out []unit) []unit {
	lastSpace := true // at the start of a block, leading spaces go
	afterWord := false
	var shift float64
	var walk func(b *box)
	walk = func(b *box) {
		switch b.kind {
		case bText:
			out = l.textUnits(out, b, shift, &lastSpace, &afterWord)
		case bBreak:
			out = append(out, unit{kind: uBreak, b: b, st: b.st, link: b.link})
			lastSpace, afterWord = true, false
		case bImage, bCheckbox, bInlineBlock:
			// Atoms are break opportunities on both sides, as ideographs
			// are (CSS Text §5.1).
			out = append(out, unit{kind: uAtom, b: b, st: b.st, link: b.link, shift: shift, wrap: wraps(b.st.WhiteSpace)})
			lastSpace, afterWord = false, false
		case bInline:
			s := shiftOf(b.st)
			shift += s
			left := b.st.Margin[3].Resolve(0, 0) + b.st.BorderWidth[3] + b.st.Padding[3].Resolve(0, 0)
			right := b.st.Margin[1].Resolve(0, 0) + b.st.BorderWidth[1] + b.st.Padding[1].Resolve(0, 0)
			out = append(out, unit{kind: uOpen, b: b, st: b.st, w: left, link: b.link, shift: shift, face: l.face(b.st)})
			for _, k := range b.kids {
				walk(k)
			}
			out = append(out, unit{kind: uClose, b: b, st: b.st, w: right, link: b.link, shift: shift, face: l.face(b.st)})
			shift -= s
		default:
			// A block-level box in inline content (fixBlocks wraps these
			// away); lay its text out inline rather than lose it.
			for _, k := range b.kids {
				walk(k)
			}
		}
	}
	for _, k := range kids {
		walk(k)
	}
	return out
}

// shiftOf is the baseline shift vertical-align asks of an inline box.
func shiftOf(st *css.Style) float64 {
	switch st.VerticalAlign {
	case css.Sub:
		return st.FontSize * 0.25
	case css.Super:
		return -st.FontSize * 0.4
	}
	return 0
}

func isCJK(r rune) bool {
	return r >= 0x2E80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF)
}

func transform(s string, t css.Transform, atWordStart bool) string {
	switch t {
	case css.Uppercase:
		return strings.ToUpper(s)
	case css.Lowercase:
		return strings.ToLower(s)
	case css.Capitalize:
		r := []rune(s)
		start := atWordStart
		for i, c := range r {
			if start && unicode.IsLetter(c) {
				r[i] = unicode.ToTitle(c)
			}
			start = unicode.IsSpace(c)
		}
		return string(r)
	}
	return s
}

func (l *layouter) textUnits(out []unit, b *box, shift float64, lastSpace, afterWord *bool) []unit {
	st := b.st
	face := l.face(st)
	ws := st.WhiteSpace
	text := transform(b.text, st.Transform, *lastSpace)
	mk := func(k unitKind, s string) unit {
		u := unit{kind: k, b: b, st: st, face: face, text: s, shift: shift, link: b.link, wrap: wraps(ws)}
		if k == uWord || k == uSpace {
			u.w = measure(face, s)
		}
		return u
	}
	if collapses(ws) {
		// Words are substrings of text: no copies.
		start := -1
		flush := func(end int) {
			if start >= 0 {
				u := mk(uWord, text[start:end])
				u.glue, *afterWord = *afterWord, true
				out = append(out, u)
				start = -1
			}
		}
		for i, r := range text {
			switch {
			case r == '\n' && ws == css.WSPreLine:
				flush(i)
				// Spaces before a preserved newline go (CSS Text §4.1.2).
				for len(out) > 0 && out[len(out)-1].kind == uSpace && out[len(out)-1].b == b {
					out = out[:len(out)-1]
				}
				out = append(out, unit{kind: uNewline, b: b, st: st, link: b.link})
				*lastSpace, *afterWord = true, false
			case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f':
				flush(i)
				*afterWord = false
				if !*lastSpace {
					u := mk(uSpace, " ")
					u.collapsible = true
					out = append(out, u)
					*lastSpace = true
				}
			default:
				*lastSpace = false
				if start >= 0 && breakBefore(text, i, r) {
					flush(i)
					*afterWord = false
				}
				if start < 0 {
					start = i
				}
			}
		}
		flush(len(text))
		return out
	}
	// pre and pre-wrap: every space is kept; runs of spaces and tabs are
	// units of their own, so pre-wrap may break after them.
	i := 0
	for i < len(text) {
		r, n := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == '\n':
			out = append(out, unit{kind: uNewline, b: b, st: st, link: b.link})
			*afterWord = false
			i += n
		case r == ' ' || r == '\t':
			j := i
			for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
				j++
			}
			u := mk(uSpace, text[i:j])
			u.tab = strings.Contains(u.text, "\t")
			out = append(out, u)
			*afterWord = false
			i = j
		default:
			j := i
			for j < len(text) {
				q, m := utf8.DecodeRuneInString(text[j:])
				if q == '\n' || q == ' ' || q == '\t' || j > i && breakBefore(text, j, q) {
					break
				}
				j += m
			}
			u := mk(uWord, text[i:j])
			u.glue = *afterWord
			out = append(out, u)
			// Stopping at an opportunity inside the word leaves no glue.
			*afterWord = j >= len(text) || text[j] == ' ' || text[j] == '\t' || text[j] == '\n'
			i = j
		}
		*lastSpace = false
	}
	return out
}

// breakBefore reports a break opportunity before text[i] (rune r) inside
// what would otherwise be one word: around CJK ideographs, and after a
// hyphen between letters or digits.
func breakBefore(text string, i int, r rune) bool {
	p, _ := utf8.DecodeLastRuneInString(text[:i])
	if isCJK(r) || isCJK(p) {
		return true
	}
	if p == '-' && i >= 2 {
		pp, _ := utf8.DecodeLastRuneInString(text[:i-1])
		return (unicode.IsLetter(pp) || unicode.IsDigit(pp)) && (unicode.IsLetter(r) || unicode.IsDigit(r))
	}
	return false
}

// measure is the advance width of s in face, with kerning.
func measure(face Face, s string) float64 {
	w := 0.0
	prev := font.GlyphID(0)
	for _, r := range s {
		g := face.Index(r)
		w += face.Kern(prev, g) + face.GlyphAdvance(g)
		prev = g
	}
	return w
}

// line is one line box being filled.
type line struct {
	items []lineItem
	x     float64 // width used, without a trailing collapsible space
	space *unit   // a pending collapsible space, placed only if content follows
	empty bool    // nothing but open/close edges yet
}

type lineItem struct {
	u    unit
	x, w float64
	frag int // for uOpen: index of the fragment it starts
}

// ifc is one inline formatting context: a block's lines.
type ifc struct {
	l        *layouter
	b        *box // the block container
	x, w     float64
	y        float64 // top of the next line
	strut    *css.Style
	open     []unit // the opening units of inline boxes still open
	lineOpen []unit // those open when the current line began
	cur      line
	lines    int
	first    float64 // first baseline, or -1
	maxLine  float64 // widest line, for measuring
	measure  bool    // only measure, emit nothing
	pos      []float64
}

// inline lays out kids as lines in the content box (x, y, w) and returns
// the height used.
func (l *layouter) inline(b *box, kids []*box, x, y, w float64, measureOnly bool) (height float64, f *ifc) {
	f = &ifc{l: l, b: b, x: x, w: w, y: y, strut: b.st, first: -1, measure: measureOnly}
	// Buffers are reused from block to block; an inline-block laid out
	// while this line is open takes buffers of its own.
	var us []unit
	if n := len(l.unitBufs); n > 0 {
		us, l.unitBufs = l.unitBufs[n-1], l.unitBufs[:n-1]
	}
	if n := len(l.lineBufs); n > 0 {
		f.cur.items, l.lineBufs = l.lineBufs[n-1], l.lineBufs[:n-1]
	}
	f.cur.empty = true
	us = l.units(kids, us[:0])
	for _, u := range us {
		f.add(u)
	}
	if !f.cur.empty || hasEdges(f.cur.items) {
		f.finish(true)
	}
	clear(us)
	clear(f.cur.items[:cap(f.cur.items)])
	l.unitBufs = append(l.unitBufs, us[:0])
	l.lineBufs = append(l.lineBufs, f.cur.items[:0])
	f.cur.items = nil
	return f.y - y, f
}

// hasEdges reports an inline box with margins, borders or padding on a
// line that has nothing else: it still makes a line box (CSS 2.1 §9.4.2).
func hasEdges(items []lineItem) bool {
	for _, it := range items {
		if it.w > 0 {
			return true
		}
	}
	return false
}

func (f *ifc) place(u unit, w float64) {
	if f.cur.space != nil {
		s := *f.cur.space
		f.cur.items = append(f.cur.items, lineItem{u: s, x: f.cur.x, w: s.w})
		f.cur.x += s.w
		f.cur.space = nil
	}
	f.cur.items = append(f.cur.items, lineItem{u: u, x: f.cur.x, w: w})
	f.cur.x += w
	if u.kind != uOpen && u.kind != uClose {
		f.cur.empty = false
	}
}

func (f *ifc) add(u unit) {
	switch u.kind {
	case uOpen:
		f.open = append(f.open, u)
		f.place(u, u.w)
	case uClose:
		if n := len(f.open); n > 0 {
			f.open = f.open[:n-1]
		}
		f.place(u, u.w)
	case uBreak, uNewline:
		f.finish(true)
	case uSpace:
		if u.collapsible {
			if f.cur.empty || f.cur.space != nil {
				return // leading, or doubled across elements
			}
			uu := u
			f.cur.space = &uu
			return
		}
		// Preserved spaces never start a wrap: under pre-wrap they hang
		// past the edge, and the next word breaks instead.
		w := u.w
		if u.tab {
			w = f.tabWidth(u)
		}
		f.place(u, w)
	case uWord, uAtom:
		if u.kind == uAtom {
			f.l.atomPlace(u.b, f.w, f.measure)
			ml := u.b.st.Margin[3].Resolve(0, 0)
			mr := u.b.st.Margin[1].Resolve(0, 0)
			u.w = u.b.w + ml + mr
		}
		pending := 0.0
		if f.cur.space != nil {
			pending = f.cur.space.w
		}
		if !f.cur.empty && f.cur.x+pending+u.w > f.w+0.001 {
			if u.wrap && !u.glue {
				// Break here, taking along any boxes opened just before.
				cut := len(f.cur.items)
				for cut > 0 && f.cur.items[cut-1].u.kind == uOpen && !f.cur.items[cut-1].u.cont {
					cut--
				}
				f.breakAt(cut)
			} else if cut := f.lastOpportunity(); cut > 0 {
				f.breakAt(cut)
				f.add(u)
				return
			}
		}
		if u.kind == uWord && u.wrap && f.cur.empty && u.w > f.w-f.cur.x+0.001 && f.w > 0 {
			f.split(u)
			return
		}
		f.place(u, u.w)
	}
}

// lastOpportunity is where the current line could last have been broken:
// after a space, or before a word or atom that may start a line. 0 means
// nowhere, short of the line's start.
func (f *ifc) lastOpportunity() int {
	items := f.cur.items
	for k := len(items) - 1; k > 0; k-- {
		u := items[k].u
		switch {
		case u.kind == uSpace && u.wrap && k+1 < len(items):
			return k + 1
		case (u.kind == uWord || u.kind == uAtom) && u.wrap && !u.glue && hasContent(items[:k]):
			// Boxes opened right before it go along.
			for k > 0 && items[k-1].u.kind == uOpen && !items[k-1].u.cont {
				k--
			}
			if hasContent(items[:k]) {
				return k
			}
			return 0
		}
	}
	return 0
}

func hasContent(items []lineItem) bool {
	for _, it := range items {
		if it.u.kind != uOpen && it.u.kind != uClose {
			return true
		}
	}
	return false
}

// breakAt ends the line before items[cut] and lays out the rest again
// on the next line.
func (f *ifc) breakAt(cut int) {
	items := f.cur.items
	var carry []unit
	for _, it := range items[cut:] {
		carry = append(carry, it.u)
	}
	if cut < len(items) {
		f.cur.x = items[cut].x
	}
	f.cur.items = items[:cut]
	f.cur.space = nil
	// The boxes open at the cut: those open when the line began, then
	// the opens and closes before the cut.
	f.open = append(f.open[:0], f.lineOpen...)
	for _, it := range items[:cut] {
		switch {
		case it.u.cont:
		case it.u.kind == uOpen:
			f.open = append(f.open, it.u)
		case it.u.kind == uClose && len(f.open) > 0:
			f.open = f.open[:len(f.open)-1]
		}
	}
	f.finish(false)
	for _, u := range carry {
		f.add(u)
	}
}

// split breaks a word too wide for any line at character boundaries, the
// way overflow-wrap: anywhere would, so long identifiers stay on screen.
func (f *ifc) split(u unit) {
	rest := u.text
	for rest != "" {
		avail := f.w - f.cur.x
		n, w := fit(u.face, rest, avail)
		if n == 0 { // not even one character fits: place one anyway
			_, sz := utf8.DecodeRuneInString(rest)
			n, w = sz, measure(u.face, rest[:sz])
		}
		part := u
		part.text, part.w = rest[:n], w
		f.place(part, w)
		rest = rest[n:]
		if rest != "" {
			f.finish(false)
		}
	}
}

// fit returns how many bytes of s fit in w, and their width.
func fit(face Face, s string, w float64) (int, float64) {
	used := 0.0
	prev := font.GlyphID(0)
	for i, r := range s {
		g := face.Index(r)
		a := face.Kern(prev, g) + face.GlyphAdvance(g)
		if used+a > w+0.001 {
			return i, used
		}
		used += a
		prev = g
	}
	return len(s), used
}

func (f *ifc) tabWidth(u unit) float64 {
	sp := measure(u.face, " ")
	stop := 8 * sp
	x := f.cur.x
	for _, r := range u.text {
		if r == '\t' && stop > 0 {
			x = (math.Floor(x/stop+1e-9) + 1) * stop
		} else {
			x += sp
		}
	}
	return x - f.cur.x
}

// metrics are a style's ascent and descent with half the leading added,
// as CSS 2.1 §10.8.1 computes an inline box's height.
func (f *ifc) metrics(st *css.Style) (above, below float64) {
	if f.measure {
		return 0, 0
	}
	face := f.l.face(st)
	a, d := face.Ascent(), face.Descent()
	half := (st.LineHeight - (a + d)) / 2
	return a + half, d + half
}

// finish ends the current line, positions it and emits it.
func (f *ifc) finish(forced bool) {
	items := f.cur.items
	used := f.cur.x
	// Trailing collapsible spaces hang and don't count (CSS Text §4.1.3).
	for len(items) > 0 {
		last := items[len(items)-1]
		if last.u.kind == uSpace && last.u.collapsible {
			items = items[:len(items)-1]
			used = last.x
			continue
		}
		break
	}
	above, below := f.metrics(f.strut)
	for _, it := range items {
		switch it.u.kind {
		case uWord, uSpace, uOpen, uClose:
			a, d := f.metrics(it.u.st)
			above = math.Max(above, a-it.u.shift)
			below = math.Max(below, d+it.u.shift)
		case uAtom:
			b := it.u.b
			mt, mb := vmargins(b)
			h := b.h + mt + mb
			base := atomBase(b, mt, h)
			above = math.Max(above, base-it.u.shift)
			below = math.Max(below, h-base+it.u.shift)
		}
	}
	lineH := above + below
	baseline := f.y + above
	if f.first < 0 {
		f.first = baseline
	}
	f.maxLine = math.Max(f.maxLine, used)
	// Horizontal alignment.
	off := 0.0
	extra := 0.0
	free := f.w - used
	switch f.b.st.TextAlign {
	case css.AlignRight:
		off = free
	case css.AlignCenter:
		off = free / 2
	case css.AlignJustify:
		if !forced && free > 0 {
			n := 0
			for _, it := range items {
				if it.u.kind == uSpace {
					n++
				}
			}
			if n > 0 {
				extra = free / float64(n)
			}
		}
	}
	if free < 0 {
		off = 0 // an overfull line starts at the left edge
	}
	if !f.measure {
		f.emit(items, baseline, f.x+off, used, extra)
	}
	f.y += lineH
	f.lines++
	// The next line reopens the inline boxes still open, without their
	// left edges (box-decoration-break: slice).
	f.cur = line{empty: true, items: f.cur.items[:0]} // emit is done with them
	f.lineOpen = append(f.lineOpen[:0], f.open...)
	for _, u := range f.open {
		u.w, u.cont = 0, true
		f.cur.items = append(f.cur.items, lineItem{u: u})
	}
}

// atomBase is how far above its bottom margin edge an atom's baseline
// sits: an inline-block's first line, or the bottom for replaced boxes
// and inline-blocks without lines.
func atomBase(b *box, mt, h float64) float64 {
	if b.kind == bInlineBlock && b.baseline >= 0 {
		return mt + b.baseline - b.y
	}
	return h
}

func vmargins(b *box) (float64, float64) {
	return b.st.Margin[0].Resolve(0, 0), b.st.Margin[2].Resolve(0, 0)
}

// emit turns a finished line into display items: inline box decorations
// first, then text and atoms, then decoration lines.
func (f *ifc) emit(items []lineItem, baseline, x0, used, extra float64) {
	l := f.l
	// Positions after justification.
	if cap(f.pos) < len(items) {
		f.pos = make([]float64, len(items))
	}
	pos := f.pos[:len(items)]
	add := 0.0
	for i, it := range items {
		pos[i] = x0 + it.x + add
		if it.u.kind == uSpace {
			add += extra
		}
	}
	end := x0 + used + add
	// Inline box fragments: from an open to its close, or to the line's end.
	type frag struct {
		b      *box
		x0, x1 float64
		shift  float64
		left   bool // the box starts on this line
		right  bool
	}
	var frags []frag
	var stack []int
	for i, it := range items {
		switch it.u.kind {
		case uOpen:
			stack = append(stack, len(frags))
			frags = append(frags, frag{b: it.u.b, x0: pos[i], x1: end, shift: it.u.shift, left: !it.u.cont})
		case uClose:
			if n := len(stack); n > 0 {
				fr := &frags[stack[n-1]]
				fr.x1, fr.right = pos[i]+it.w, true
				stack = stack[:n-1]
			}
		}
	}
	for _, fr := range frags {
		st := fr.b.st
		if st.Background.A == 0 && st.BorderWidth == [4]float64{} {
			continue
		}
		a, d := l.face(st).Ascent(), l.face(st).Descent()
		shift := fr.shift
		top := baseline + shift - a - st.Padding[0].Resolve(0, 0) - st.BorderWidth[0]
		bot := baseline + shift + d + st.Padding[2].Resolve(0, 0) + st.BorderWidth[2]
		x0, x1 := fr.x0, fr.x1
		if fr.left {
			x0 += st.Margin[3].Resolve(0, 0)
		}
		if fr.right {
			x1 -= st.Margin[1].Resolve(0, 0)
		}
		if st.Background.A > 0 && !st.Hidden {
			l.add(Item{Kind: KRect, X: x0, Y: top, W: x1 - x0, H: bot - top, Color: st.Background, Link: -1})
		}
		w := st.BorderWidth
		if !fr.left {
			w[3] = 0
		}
		if !fr.right {
			w[1] = 0
		}
		if w != [4]float64{} && !st.Hidden {
			l.add(Item{Kind: KBorder, X: x0, Y: top, W: x1 - x0, H: bot - top, Widths: w, Styles: st.BorderStyle, Colors: st.BorderColor, Link: -1})
		}
	}
	// Text runs and atoms.
	var run *Item
	var runSt *css.Style
	var decos []Item
	flushRun := func() {
		if run != nil {
			l.add(*run)
			decos = append(decos, decorations(runSt, run)...)
			run = nil
		}
	}
	for i, it := range items {
		u := it.u
		switch u.kind {
		case uWord, uSpace:
			if u.st.Hidden {
				flushRun()
				continue
			}
			b := baseline + u.shift
			if run == nil || runSt != u.st || run.Link != u.link || run.Baseline != b {
				flushRun()
				a, d := u.face.Ascent(), u.face.Descent()
				run = &Item{Kind: KText, X: pos[i], Y: b - a, H: a + d, Baseline: b, Face: u.face, Color: u.st.Color, Link: u.link}
				runSt = u.st
			}
			if u.kind == uWord {
				gx := pos[i] - run.X
				prev := font.GlyphID(0)
				for _, r := range u.text {
					g := u.face.Index(r)
					gx += u.face.Kern(prev, g)
					run.Glyphs = append(run.Glyphs, Glyph{G: g, X: float32(gx), R: r})
					gx += u.face.GlyphAdvance(g)
					prev = g
				}
			}
			run.W = pos[i] + it.w - run.X
		case uAtom:
			flushRun()
			b := u.b
			mt, mb := vmargins(b)
			h := b.h + mt + mb
			base := atomBase(b, mt, h)
			ml := b.st.Margin[3].Resolve(0, 0)
			l.atomEmit(b, pos[i]+ml, baseline+u.shift-base+mt, u.link)
		default:
			flushRun()
		}
	}
	flushRun()
	for _, d := range decos {
		l.add(d)
	}
}

// decorations draws underline, overline and line-through for a run.
func decorations(st *css.Style, run *Item) []Item {
	if st.Decoration == 0 || run.W <= 0 {
		return nil
	}
	thick := math.Max(1, math.Round(st.FontSize/14))
	var out []Item
	addLine := func(y float64) {
		out = append(out, Item{Kind: KRect, X: run.X, Y: math.Round(y), W: run.W, H: thick, Color: st.Color, Link: -1})
	}
	if st.Decoration&css.Underline != 0 {
		addLine(run.Baseline + st.FontSize*0.12)
	}
	if st.Decoration&css.Overline != 0 {
		addLine(run.Y)
	}
	if st.Decoration&css.LineThrough != 0 {
		addLine(run.Baseline - st.FontSize*0.3)
	}
	return out
}
