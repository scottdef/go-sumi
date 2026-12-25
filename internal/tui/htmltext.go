package tui

import (
	"bytes"
	"html"
	"strconv"
	"strings"
)

// Span is text in one style.
type Span struct {
	Text string
	S    Style
}

// Line is one line of a preview.
type Line []Span

// Limits that keep a hostile page from growing the preview without bound.
const (
	maxLines = 20000
	maxDepth = 256
	maxLinks = 1000
	maxRows  = 2000
	maxCols  = 64
)

// htmlText lays HTML out as styled text width cells wide: paragraphs
// wrapped, headings and emphasis styled, lists bulleted, quotes barred,
// <pre> kept (wrapped at the edge), tables aligned, links numbered with
// the addresses listed at the end, and scripts and styles left out. Every
// line is at most width cells. It is a reader's view, not a browser: no
// CSS, no scripts, and tolerant of tags left open.
func htmlText(src []byte, width int) []Line {
	l := &layout{width: max(width, 8)}
	l.run(src)
	return l.finish()
}

type frame struct {
	name   string
	style  bool // pushed an inline style
	block  bool // pushed a line prefix
	list   bool
	n      int // the next number, in an <ol>
	brkEnd int
	pre    bool
	skip   bool
	link   string
	quote  bool
	table  bool
	cell   bool
}

type prefix struct {
	first, rest []Span
	used        bool
}

type cell struct {
	spans Line
	head  bool
	space bool
}

type table struct {
	rows  [][]*cell
	depth int // tables inside this one, whose tags are ignored
}

type layout struct {
	width   int
	lines   []Line
	cur     Line
	curW    int
	prefW   int
	started bool
	space   bool
	brk     int // 1: start a new line; 2: and leave a blank one
	full    bool

	open   []frame
	styles []Style
	blocks []prefix
	used   int // blocks[:used] have all shown their first line
	skip   int
	pre    int
	fresh  bool // just inside <pre>, where a first newline is dropped
	links  []string
	tab    *table
	cell   *cell
}

func (l *layout) style() Style {
	var s Style
	for _, o := range l.styles {
		s.A |= o.A
		if o.FG != Default {
			s.FG = o.FG
		}
	}
	return s
}

func (l *layout) add(text string, s Style) {
	if text == "" {
		return
	}
	if n := len(l.cur); n > 0 && l.cur[n-1].S == s {
		l.cur[n-1].Text += text
	} else {
		l.cur = append(l.cur, Span{text, s})
	}
	l.curW += textWidth(text)
}

func (l *layout) startLine() {
	l.cur, l.curW, l.started = nil, 0, true
	limit := l.width / 2
	for i := range l.blocks {
		if l.curW >= limit { // the prefix is full: the rest only count as shown
			for j := max(i, l.used); j < len(l.blocks); j++ {
				l.blocks[j].used = true
			}
			break
		}
		b := &l.blocks[i]
		spans := b.rest
		if !b.used {
			spans = b.first
		}
		b.used = true
		for _, sp := range spans {
			t := clip(sp.Text, limit-l.curW)
			l.add(t, sp.S)
		}
	}
	l.used = len(l.blocks)
	l.prefW = l.curW
}

func (l *layout) newline() {
	if l.full {
		return
	}
	l.lines = append(l.lines, l.cur)
	l.cur, l.curW, l.started = nil, 0, false
	if len(l.lines) >= maxLines {
		l.full = true
	}
}

// blankLine is a separator line: just the bars of open quotes.
func (l *layout) blankLine() Line {
	var ln Line
	w := 0
	for _, b := range l.blocks {
		if w >= l.width/2 {
			break
		}
		for _, sp := range b.rest {
			t := clip(sp.Text, l.width/2-w)
			w += textWidth(t)
			ln = append(ln, Span{t, sp.S})
		}
	}
	for len(ln) > 0 {
		last := &ln[len(ln)-1]
		last.Text = strings.TrimRight(last.Text, " ")
		if last.Text != "" {
			break
		}
		ln = ln[:len(ln)-1]
	}
	return ln
}

func blankText(ln Line) bool {
	for _, sp := range ln {
		if strings.Trim(sp.Text, " │") != "" {
			return false
		}
	}
	return true
}

func (l *layout) breakLine(n int) { l.brk = max(l.brk, n) }

func (l *layout) flushBreaks() {
	if l.brk == 0 {
		return
	}
	if l.started {
		l.newline()
	}
	if l.brk == 2 && len(l.lines) > 0 && !blankText(l.lines[len(l.lines)-1]) && !l.full {
		l.lines = append(l.lines, l.blankLine())
	}
	l.brk, l.space = 0, false
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func (l *layout) text(s string) {
	if l.skip > 0 || s == "" || l.full {
		return
	}
	if l.pre > 0 && l.tab == nil {
		l.preText(s)
		return
	}
	for s != "" {
		i := 0
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i > 0 {
			l.space = true
			if l.cell != nil {
				l.cell.space = true
			}
			s = s[i:]
		}
		j := 0
		for j < len(s) && !isSpace(s[j]) {
			j++
		}
		if j > 0 {
			l.word(s[:j], l.style())
			s = s[j:]
		}
	}
}

func (l *layout) word(w string, st Style) {
	w = strings.Map(printable, w)
	if l.tab != nil {
		if c := l.cell; c != nil {
			if c.space && len(c.spans) > 0 {
				c.spans = append(c.spans, Span{" ", Style{}})
			}
			c.spans = append(c.spans, Span{w, st})
			c.space = false
		}
		return
	}
	l.flushBreaks()
	if !l.started {
		l.startLine()
		l.space = false
	}
	ww := textWidth(w)
	if l.curW > l.prefW {
		gap := 0
		if l.space {
			gap = 1
		}
		if l.curW+gap+ww > l.width {
			l.newline()
			l.startLine()
		} else if gap == 1 {
			l.add(" ", Style{})
		}
	}
	l.space = false
	for l.curW+textWidth(w) > l.width { // longer than a line: break it
		part := clip(w, l.width-l.curW)
		if part == "" {
			if l.curW == l.prefW {
				return // not even one rune fits beside the prefix
			}
		} else {
			l.add(part, st)
			w = w[len(part):]
		}
		l.newline()
		l.startLine()
	}
	l.add(w, st)
}

func (l *layout) preText(s string) {
	for _, r := range s {
		if l.full {
			return
		}
		if l.fresh {
			l.fresh = false
			if r == '\n' {
				continue
			}
		}
		l.flushBreaks()
		if !l.started {
			l.startLine()
		}
		switch {
		case r == '\n':
			l.newline()
			continue
		case r == '\r':
			continue
		case r == '\t':
			n := 4 - (l.curW-l.prefW)%4
			if l.curW+n > l.width {
				l.newline()
				l.startLine()
				n = 4
			}
			l.add(strings.Repeat(" ", min(n, l.width-l.curW)), l.style())
			continue
		}
		rw := runeWidth(printable(r))
		if l.curW+rw > l.width {
			l.newline()
			l.startLine()
			if l.curW+rw > l.width {
				continue
			}
		}
		l.add(string(printable(r)), l.style())
	}
}

var void = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
}

var skipped = map[string]bool{
	"script": true, "style": true, "head": true, "template": true, "svg": true, "math": true,
	"noscript": true, "iframe": true, "object": true, "select": true, "title": true, "textarea": true,
	"button": true, "canvas": true, "video": true, "audio": true,
}

// rawText elements hold text up to their end tag, with no tags inside.
var rawText = map[string]bool{"script": true, "style": true, "title": true, "textarea": true, "xmp": true}

var lineBlock = map[string]bool{
	"div": true, "section": true, "article": true, "header": true, "footer": true, "nav": true,
	"main": true, "aside": true, "address": true, "details": true, "summary": true, "figcaption": true,
	"form": true, "fieldset": true, "legend": true, "hgroup": true, "center": true, "body": true,
	"html": true, "dt": true, "caption": true,
}

var paraBlock = map[string]bool{
	"p": true, "figure": true, "pre": true, "blockquote": true, "table": true, "dl": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "ul": true, "ol": true,
}

var inlineStyle = map[string]Style{
	"b": {A: Bold}, "strong": {A: Bold}, "i": {A: Italic}, "em": {A: Italic}, "cite": {A: Italic},
	"var": {A: Italic}, "dfn": {A: Italic}, "u": {A: Underline}, "ins": {A: Underline},
	"s": {A: Strike}, "del": {A: Strike}, "strike": {A: Strike}, "mark": {A: Reverse},
	"small": {A: Dim}, "code": {FG: Yellow}, "kbd": {FG: Yellow}, "samp": {FG: Yellow}, "tt": {FG: Yellow},
	"h1": {A: Bold | Underline, FG: Magenta}, "h2": {A: Bold, FG: Cyan}, "h3": {A: Bold, FG: Blue},
	"h4": {A: Bold}, "h5": {A: Bold}, "h6": {A: Bold | Dim}, "dt": {A: Bold}, "th": {A: Bold},
}

// hlClass styles hl's highlighting classes in fenced code.
var hlClass = map[string]Style{
	"k": {A: Bold, FG: Blue}, "s": {FG: Green}, "c": {A: Italic, FG: Gray}, "n": {FG: Cyan},
}

var gray = Style{FG: Gray}

func (l *layout) closeIf(names ...string) {
	if n := len(l.open); n > 0 {
		for _, name := range names {
			if l.open[n-1].name == name {
				l.end(name)
				return
			}
		}
	}
}

// within reports whether name is open more recently than any of stop.
func (l *layout) within(name string, stop ...string) bool {
	for i := len(l.open) - 1; i >= 0; i-- {
		n := l.open[i].name
		if n == name {
			return true
		}
		for _, s := range stop {
			if n == s {
				return false
			}
		}
	}
	return false
}

func (l *layout) start(name string, attr map[string]string) {
	if l.full || len(l.open) >= maxDepth {
		return
	}
	if l.skip > 0 {
		if !void[name] {
			f := frame{name: name, skip: skipped[name]}
			if f.skip {
				l.skip++
			}
			l.open = append(l.open, f)
		}
		return
	}
	if t := l.tab; t != nil && l.tableTag(name, true) {
		return
	}
	// Tags left open: HTML closes them implicitly.
	if paraBlock[name] || lineBlock[name] || name == "li" || name == "hr" {
		l.closeIf("p")
	}
	switch name {
	case "li":
		if l.within("li", "ul", "ol") {
			l.end("li")
		}
	case "dt", "dd":
		l.closeIf("dt", "dd")
	}

	switch name {
	case "br":
		l.flushBreaks()
		if l.started {
			l.newline()
		} else if !l.full {
			l.lines = append(l.lines, l.blankLine())
		}
		l.space = false
		return
	case "hr":
		l.breakLine(2)
		l.flushBreaks()
		l.startLine()
		l.add(strings.Repeat("─", max(l.width-l.curW, 0)), gray)
		l.newline()
		l.breakLine(2)
		return
	case "img":
		alt := strings.TrimSpace(attr["alt"])
		if alt == "" {
			l.word("[image]", Style{A: Dim})
		} else {
			l.word("[image:", Style{A: Dim})
			l.space = true
			l.text(alt)
			l.word("]", Style{A: Dim})
			l.space = false
		}
		return
	case "input":
		if strings.EqualFold(attr["type"], "checkbox") {
			box := "[ ]"
			if _, ok := attr["checked"]; ok {
				box = "[x]"
			}
			l.word(box, l.style())
			l.space = true
		}
		return
	}
	if void[name] {
		return
	}
	f := frame{name: name}
	if skipped[name] {
		f.skip = true
		l.skip++
		l.open = append(l.open, f)
		return
	}
	nested := l.within("li", "body")
	switch {
	case paraBlock[name]:
		if (name == "ul" || name == "ol") && nested {
			l.breakLine(1)
			f.brkEnd = 1
		} else {
			l.breakLine(2)
			f.brkEnd = 2
		}
	case lineBlock[name], name == "li", name == "dd", name == "tr":
		l.breakLine(1)
		f.brkEnd = 1
	}
	switch name {
	case "li", "blockquote", "dd", "pre":
		if l.tab == nil {
			l.flushBreaks() // the gap before belongs outside the new prefix
		}
	}
	if s, ok := inlineStyle[name]; ok && !(name == "code" && l.pre > 0) {
		f.style = true
		l.styles = append(l.styles, s)
	}
	switch name {
	case "ul", "ol":
		f.list, f.n = true, 1
		if n, err := strconv.Atoi(attr["start"]); err == nil && name == "ol" {
			f.n = n
		}
	case "li":
		bullet := "• "
		for i := len(l.open) - 1; i >= 0; i-- {
			if o := &l.open[i]; o.list {
				if o.name == "ol" {
					bullet = strconv.Itoa(o.n) + ". "
					o.n++
				} else if l.depth("ul") > 1 {
					bullet = "◦ "
				}
				break
			}
		}
		f.block = true
		l.blocks = append(l.blocks, prefix{first: Line{{bullet, gray}}, rest: Line{{strings.Repeat(" ", textWidth(bullet)), Style{}}}})
	case "blockquote":
		f.block = true
		bar := Line{{"│ ", gray}}
		l.blocks = append(l.blocks, prefix{first: bar, rest: bar})
	case "dd":
		f.block = true
		ind := Line{{"    ", Style{}}}
		l.blocks = append(l.blocks, prefix{first: ind, rest: ind})
	case "pre":
		f.pre, f.block = true, true
		l.pre++
		l.fresh = true
		ind := Line{{"  ", Style{}}}
		l.blocks = append(l.blocks, prefix{first: ind, rest: ind})
	case "a":
		if h := strings.TrimSpace(attr["href"]); h != "" {
			f.style = true
			l.styles = append(l.styles, Style{A: Underline, FG: Blue})
			if !strings.HasPrefix(h, "#") && !strings.HasPrefix(strings.ToLower(h), "javascript:") {
				f.link = h
			}
		}
	case "span":
		if s, ok := hlClass[attr["class"]]; ok {
			f.style = true
			l.styles = append(l.styles, s)
		}
	case "q":
		f.quote = true
		l.word("“", l.style())
		l.space = false
	case "table":
		f.table = true
		l.tab = &table{}
	}
	l.open = append(l.open, f)
}

func (l *layout) depth(name string) int {
	n := 0
	for _, o := range l.open {
		if o.name == name {
			n++
		}
	}
	return n
}

// tableTag handles a tag inside a table, reporting whether it did.
func (l *layout) tableTag(name string, start bool) bool {
	t := l.tab
	if name == "table" {
		if start {
			t.depth++
			return true
		}
		if t.depth > 0 {
			t.depth--
			return true
		}
		return false // the end of the table itself
	}
	if t.depth > 0 {
		return name == "tr" || name == "td" || name == "th"
	}
	switch name {
	case "tr":
		if start && len(t.rows) < maxRows {
			t.rows = append(t.rows, nil)
		}
		l.cell = nil
		return true
	case "td", "th":
		if !start {
			l.cell = nil
			return true
		}
		if len(t.rows) == 0 {
			t.rows = append(t.rows, nil)
		}
		r := &t.rows[len(t.rows)-1]
		if len(*r) < maxCols && len(t.rows) <= maxRows {
			l.cell = &cell{head: name == "th"}
			*r = append(*r, l.cell)
		} else {
			l.cell = nil
		}
		return true
	}
	return false
}

func (l *layout) end(name string) {
	if l.tab != nil && l.skip == 0 && l.tableTag(name, false) {
		return
	}
	i := len(l.open) - 1
	for ; i >= 0 && l.open[i].name != name; i-- {
	}
	if i < 0 {
		return // an end tag with no start: ignore it
	}
	for len(l.open) > i {
		f := l.open[len(l.open)-1]
		l.open = l.open[:len(l.open)-1]
		l.pop(f)
	}
}

func (l *layout) pop(f frame) {
	if f.skip {
		l.skip--
		return
	}
	if l.skip > 0 {
		return
	}
	if f.quote {
		l.space = false
		l.word("”", l.style())
	}
	if f.link != "" && len(l.links) < maxLinks {
		l.links = append(l.links, f.link)
		l.space = false
		l.word("["+strconv.Itoa(len(l.links))+"]", Style{FG: Gray})
	}
	if f.style {
		l.styles = l.styles[:len(l.styles)-1]
	}
	if f.pre {
		l.pre--
		l.fresh = false
	}
	if f.block {
		l.blocks = l.blocks[:len(l.blocks)-1]
		l.used = min(l.used, len(l.blocks))
	}
	if f.table {
		t := l.tab
		l.tab, l.cell = nil, nil
		l.renderTable(t)
	}
	if f.brkEnd > 0 {
		l.breakLine(f.brkEnd)
	}
}

func (l *layout) renderTable(t *table) {
	cols := 0
	for _, r := range t.rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return
	}
	l.breakLine(2)
	l.flushBreaks()
	l.startLine()
	avail := l.width - l.curW - 3*(cols-1)
	l.started = false
	w := make([]int, cols)
	for _, r := range t.rows {
		for i, c := range r {
			w[i] = max(w[i], spansWidth(c.spans))
		}
	}
	for i := range w {
		w[i] = min(w[i], max(avail, cols))
	}
	for sum(w) > avail { // shrink the widest column until it fits
		wi := 0
		for i := range w {
			if w[i] > w[wi] {
				wi = i
			}
		}
		if w[wi] <= 1 {
			break
		}
		w[wi]--
	}
	sep := Span{" │ ", gray}
	for ri, r := range t.rows {
		l.startLine()
		for i := 0; i < cols; i++ {
			if i > 0 {
				l.addClipped(sep)
			}
			var sp Line
			if i < len(r) {
				sp = r[i].spans
			}
			used := 0
			for _, s := range sp {
				t := clip(s.Text, w[i]-used)
				if r[i].head {
					s.S.A |= Bold
				}
				l.addClipped(Span{t, s.S})
				used += textWidth(t)
			}
			if i < cols-1 {
				l.addClipped(Span{strings.Repeat(" ", max(w[i]-used, 0)), Style{}})
			}
		}
		l.newline()
		if ri == 0 && len(r) > 0 && r[0].head && len(t.rows) > 1 {
			l.startLine()
			for i := 0; i < cols; i++ {
				if i > 0 {
					l.addClipped(Span{"─┼─", gray})
				}
				l.addClipped(Span{strings.Repeat("─", w[i]), gray})
			}
			l.newline()
		}
	}
	l.breakLine(2)
}

// addClipped adds what fits on the line.
func (l *layout) addClipped(s Span) { l.add(clip(s.Text, l.width-l.curW), s.S) }

func spansWidth(ln Line) int {
	n := 0
	for _, s := range ln {
		n += textWidth(s.Text)
	}
	return n
}

func sum(v []int) int {
	n := 0
	for _, x := range v {
		n += x
	}
	return n
}

func (l *layout) finish() []Line {
	for len(l.open) > 0 { // close what was left open
		l.end(l.open[len(l.open)-1].name)
	}
	if l.started {
		l.newline()
	}
	for len(l.lines) > 0 && blankText(l.lines[len(l.lines)-1]) {
		l.lines = l.lines[:len(l.lines)-1]
	}
	if l.full {
		l.lines = append(l.lines, Line{{"…", gray}})
	}
	if len(l.links) > 0 {
		l.lines = append(l.lines, nil)
		for i, h := range l.links {
			t := clip("["+strconv.Itoa(i+1)+"] "+strings.Map(printable, h), l.width)
			l.lines = append(l.lines, Line{{t, gray}})
		}
	}
	return l.lines
}

// run tokenizes src and feeds the layout.
func (l *layout) run(src []byte) {
	for i := 0; i < len(src) && !l.full; {
		if src[i] != '<' {
			j := bytes.IndexByte(src[i:], '<')
			if j < 0 {
				j = len(src) - i
			}
			l.text(html.UnescapeString(string(src[i : i+j])))
			i += j
			continue
		}
		rest := src[i:]
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			e := bytes.Index(rest[4:], []byte("-->"))
			if e < 0 {
				return
			}
			i += 4 + e + 3
		case bytes.HasPrefix(rest, []byte("<!")), bytes.HasPrefix(rest, []byte("<?")):
			e := bytes.IndexByte(rest, '>')
			if e < 0 {
				return
			}
			i += e + 1
		case bytes.HasPrefix(rest, []byte("</")):
			name, _ := tagName(rest[2:])
			e := bytes.IndexByte(rest, '>')
			if e < 0 { // no '>' anywhere after: the rest is text
				l.text(html.UnescapeString(string(rest)))
				return
			}
			if name == "" {
				l.text("<")
				i++
				continue
			}
			l.end(name)
			i += e + 1
		default:
			name, n := tagName(rest[1:])
			if name == "" {
				l.text("<")
				i++
				continue
			}
			attr, e, self := attrs(rest, 1+n)
			if e < 0 {
				return
			}
			i += e
			l.start(name, attr)
			if rawText[name] && !self {
				k := indexFold(src[i:], "</"+name)
				if k < 0 {
					k = len(src) - i
				}
				l.text(html.UnescapeString(string(src[i : i+k])))
				i += k
			} else if self && !void[name] {
				l.end(name)
			}
		}
	}
}

func tagName(b []byte) (string, int) {
	if len(b) == 0 || !(b[0]|0x20 >= 'a' && b[0]|0x20 <= 'z') {
		return "", 0
	}
	n := 1
	for n < len(b) && n < 64 {
		c := b[n]
		if c|0x20 >= 'a' && c|0x20 <= 'z' || c >= '0' && c <= '9' || c == '-' || c == ':' {
			n++
			continue
		}
		break
	}
	return strings.ToLower(string(b[:n])), n
}

// attrs reads attributes from b[i:] up to '>', returning them, the index
// after '>', and whether the tag ended "/>". The index is -1 if the tag
// never ends.
func attrs(b []byte, i int) (map[string]string, int, bool) {
	var m map[string]string
	for i < len(b) {
		for i < len(b) && (isSpace(b[i]) || b[i] == '/') {
			if b[i] == '/' && i+1 < len(b) && b[i+1] == '>' {
				return m, i + 2, true
			}
			i++
		}
		if i >= len(b) {
			break
		}
		if b[i] == '>' {
			return m, i + 1, false
		}
		j := i
		for j < len(b) && !isSpace(b[j]) && b[j] != '=' && b[j] != '>' && b[j] != '/' {
			j++
		}
		name := strings.ToLower(string(b[i:j]))
		i = j
		for i < len(b) && isSpace(b[i]) {
			i++
		}
		val := ""
		if i < len(b) && b[i] == '=' {
			i++
			for i < len(b) && isSpace(b[i]) {
				i++
			}
			if i < len(b) && (b[i] == '"' || b[i] == '\'') {
				q := b[i]
				e := bytes.IndexByte(b[i+1:], q)
				if e < 0 {
					return m, -1, false
				}
				val = string(b[i+1 : i+1+e])
				i += e + 2
			} else {
				j := i
				for j < len(b) && !isSpace(b[j]) && b[j] != '>' {
					j++
				}
				val = string(b[i:j])
				i = j
			}
		}
		if name != "" && len(m) < 32 {
			if m == nil {
				m = map[string]string{}
			}
			m[name] = html.UnescapeString(val)
		}
	}
	return m, -1, false
}

// indexFold is bytes.Index for an ASCII needle, ignoring case.
func indexFold(b []byte, needle string) int {
	n := len(needle)
	for i := 0; i+n <= len(b); i++ {
		if bytes.EqualFold(b[i:i+n], []byte(needle)) {
			return i
		}
	}
	return -1
}
