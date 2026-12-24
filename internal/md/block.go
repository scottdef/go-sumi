package md

import (
	"regexp"
	"strings"
)

// The block parser follows the CommonMark spec's "parsing strategy" appendix,
// as the reference implementations do: each line first matches the open
// containers, then may open new blocks, then lands in a leaf.

type kind uint8

const (
	kDoc kind = iota
	kQuote
	kList
	kItem
	kPara
	kHeading
	kHR
	kCode
	kHTML
	kTable
	// inlines
	kText
	kSoft
	kHard
	kCodeSpan
	kEmph
	kStrong
	kDel
	kLink
	kImage
	kRawHTML
)

type listData struct {
	ordered   bool
	bullet    byte // '-', '+', '*' for bullets
	delim     byte // '.' or ')' for ordered lists
	start     int
	padding   int
	markerOff int
	tight     bool
}

// node is a block or an inline. Most nodes are text, so the fields only
// some kinds need live in ext, allocated just for those kinds.
type node struct {
	kind                kind
	open                bool
	lastLineBlank       bool
	lastLineChecked     bool
	task                byte // a task item's paragraph: ' ' open, 'x' done
	line                int  // first source line, 1-based
	parent, first, last *node
	prev, next          *node
	content             []byte // raw text of a leaf block, before inline parsing
	literal             string // code, raw HTML, text and code spans
	*ext
}

type ext struct {
	list               *listData
	level              int // heading
	fenced             bool
	fenceChar          byte
	fenceLen, fenceOff int
	info               string
	htmlType           int
	dest, title        string // links and images
	align              []byte // table columns: 'l', 'c', 'r' or 0
	rows               [][]string
}

// needsExt lists the kinds that use ext's fields.
func needsExt(k kind) bool {
	switch k {
	case kList, kItem, kHeading, kCode, kHTML, kTable, kLink, kImage:
		return true
	}
	return false
}

func newNode(k kind) *node {
	n := &node{kind: k}
	if needsExt(k) {
		n.ext = &ext{}
	}
	return n
}

func (n *node) appendChild(c *node) {
	c.unlink()
	c.parent = n
	if n.last != nil {
		n.last.next = c
		c.prev = n.last
	} else {
		n.first = c
	}
	n.last = c
}

func (n *node) insertAfter(s *node) {
	s.unlink()
	s.next = n.next
	if s.next != nil {
		s.next.prev = s
	}
	s.prev = n
	n.next = s
	s.parent = n.parent
	if s.next == nil && s.parent != nil {
		s.parent.last = s
	}
}

func (n *node) unlink() {
	if n.prev != nil {
		n.prev.next = n.next
	} else if n.parent != nil {
		n.parent.first = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else if n.parent != nil {
		n.parent.last = n.prev
	}
	n.parent, n.next, n.prev = nil, nil, nil
}

func canContain(parent, child kind) bool {
	switch parent {
	case kDoc, kQuote, kItem:
		return child != kItem
	case kList:
		return child == kItem
	}
	return false
}

func acceptsLines(k kind) bool { return k == kPara || k == kCode || k == kHTML || k == kTable }

type ref struct{ dest, title string }

type parser struct {
	doc, tip, oldtip, lastMatched *node

	line                             string
	lineNo                           int
	offset, column                   int
	nextNonspace, nextNonspaceColumn int
	indent                           int
	indented, blank, partialTab      bool
	allClosed                        bool

	refs map[string]ref
	emit func(*node) // called with each top-level block as it closes
	in   inlineParser
}

func newParser(refs map[string]ref, emit func(*node)) *parser {
	doc := &node{kind: kDoc, open: true, line: 1, ext: &ext{}}
	p := &parser{doc: doc, tip: doc, oldtip: doc, refs: refs, emit: emit}
	p.in.refs = refs
	return p
}

func (p *parser) peek(i int) int {
	if i < len(p.line) {
		return int(p.line[i])
	}
	return -1
}

func isSpaceTab(c int) bool { return c == ' ' || c == '\t' }

func (p *parser) findNextNonspace() {
	i, cols := p.offset, p.column
	c := -1
	for i < len(p.line) {
		c = int(p.line[i])
		if c == ' ' {
			i++
			cols++
		} else if c == '\t' {
			i++
			cols += 4 - cols%4
		} else {
			break
		}
		c = -1
	}
	p.blank = c == -1 || c == '\n' || c == '\r'
	p.nextNonspace, p.nextNonspaceColumn = i, cols
	p.indent = cols - p.column
	p.indented = p.indent >= 4
}

func (p *parser) advanceNextNonspace() {
	p.offset, p.column, p.partialTab = p.nextNonspace, p.nextNonspaceColumn, false
}

// advanceOffset moves count characters, or count columns when columns is set
// (a tab may then be consumed only partly).
func (p *parser) advanceOffset(count int, columns bool) {
	for count > 0 && p.offset < len(p.line) {
		if p.line[p.offset] == '\t' {
			toTab := 4 - p.column%4
			if columns {
				p.partialTab = toTab > count
				adv := min(toTab, count)
				p.column += adv
				if !p.partialTab {
					p.offset++
				}
				count -= adv
			} else {
				p.partialTab = false
				p.column += toTab
				p.offset++
				count--
			}
		} else {
			p.partialTab = false
			p.offset++
			p.column++
			count--
		}
	}
}

func (p *parser) addLine() {
	if p.partialTab {
		p.offset++
		p.tip.content = append(p.tip.content, strings.Repeat(" ", 4-p.column%4)...)
	}
	p.tip.content = append(p.tip.content, p.line[p.offset:]...)
	p.tip.content = append(p.tip.content, '\n')
}

func (p *parser) addChild(k kind, offset int) *node {
	for !canContain(p.tip.kind, k) {
		p.finalize(p.tip, p.lineNo-1)
	}
	n := newNode(k)
	n.open, n.line = true, p.lineNo
	p.tip.appendChild(n)
	p.tip = n
	return n
}

func (p *parser) closeUnmatchedBlocks() {
	if p.allClosed {
		return
	}
	for p.oldtip != p.lastMatched {
		parent := p.oldtip.parent
		p.finalize(p.oldtip, p.lineNo-1)
		p.oldtip = parent
	}
	p.allClosed = true
}

// cont reports whether line continues the open block c: 0 matched,
// 1 not matched, 2 the line was consumed (a closing code fence).
func (p *parser) cont(c *node) int {
	switch c.kind {
	case kQuote:
		if !p.indented && p.peek(p.nextNonspace) == '>' {
			p.advanceNextNonspace()
			p.advanceOffset(1, false)
			if isSpaceTab(p.peek(p.offset)) {
				p.advanceOffset(1, true)
			}
			return 0
		}
		return 1
	case kItem:
		if p.blank {
			if c.first == nil {
				return 1 // a list item can begin with at most one blank line
			}
			p.advanceNextNonspace()
		} else if p.indent >= c.list.markerOff+c.list.padding {
			p.advanceOffset(c.list.markerOff+c.list.padding, true)
		} else {
			return 1
		}
		return 0
	case kHeading, kHR:
		return 1
	case kCode:
		if c.fenced {
			if p.indent <= 3 && p.peek(p.nextNonspace) == int(c.fenceChar) {
				if n := closingFence(p.line[p.nextNonspace:], c.fenceChar); n >= c.fenceLen {
					p.finalize(c, p.lineNo)
					return 2
				}
			}
			for i := c.fenceOff; i > 0 && isSpaceTab(p.peek(p.offset)); i-- {
				p.advanceOffset(1, true)
			}
		} else if p.indent >= 4 {
			p.advanceOffset(4, true)
		} else if p.blank {
			p.advanceNextNonspace()
		} else {
			return 1
		}
		return 0
	case kHTML:
		if p.blank && (c.htmlType == 6 || c.htmlType == 7) {
			return 1
		}
		return 0
	case kPara, kTable:
		if p.blank {
			return 1
		}
		return 0
	}
	return 0
}

// closingFence returns the length of a run of ch that is the whole line
// apart from trailing spaces and tabs, or 0.
func closingFence(s string, ch byte) int {
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 || strings.Trim(s[n:], " \t") != "" {
		return 0
	}
	return n
}

func (p *parser) finalize(b *node, line int) {
	above := b.parent
	b.open = false
	switch b.kind {
	case kPara:
		hadRefs := false
		for len(b.content) > 0 && b.content[0] == '[' {
			n := p.in.parseReference(string(b.content))
			if n == 0 {
				break
			}
			b.content = b.content[n:]
			hadRefs = true
		}
		if hadRefs && isBlank(b.content) {
			b.unlink()
		}
	case kCode:
		s := string(b.content)
		b.content = nil
		if b.fenced {
			first, rest, _ := strings.Cut(s, "\n")
			b.info = unescapeString(strings.Trim(first, " \t"))
			b.literal = rest
		} else {
			lines := strings.Split(s, "\n")
			for len(lines) > 0 && strings.Trim(lines[len(lines)-1], " \t") == "" {
				lines = lines[:len(lines)-1]
			}
			b.literal = strings.Join(lines, "\n") + "\n"
		}
	case kHTML:
		b.literal = strings.TrimSuffix(string(b.content), "\n")
		b.content = nil
	case kList:
		b.list.tight = true
	outer:
		for item := b.first; item != nil; item = item.next {
			if endsWithBlankLine(item) && item.next != nil {
				b.list.tight = false
				break
			}
			for sub := item.first; sub != nil; sub = sub.next {
				if endsWithBlankLine(sub) && (item.next != nil || sub.next != nil) {
					b.list.tight = false
					break outer
				}
			}
		}
	case kTable:
		finalizeTable(b)
	}
	p.tip = above
	if b.parent == p.doc && p.doc != nil {
		p.emit(b)
		b.unlink() // rendered: let it go, so memory follows one block, not the document
	}
}

func isBlank(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return false
		}
	}
	return true
}

func endsWithBlankLine(b *node) bool {
	for b != nil {
		if b.lastLineBlank {
			return true
		}
		if !b.lastLineChecked && (b.kind == kList || b.kind == kItem) {
			b.lastLineChecked = true
			b = b.last
		} else {
			b.lastLineChecked = true
			break
		}
	}
	return false
}

func (p *parser) incorporate(ln string) {
	allMatched := true
	container := p.doc
	p.oldtip = p.tip
	p.offset, p.column, p.blank, p.partialTab = 0, 0, false, false
	p.lineNo++
	if strings.IndexByte(ln, 0) >= 0 {
		ln = strings.ReplaceAll(ln, "\x00", "\uFFFD")
	}
	p.line = ln

	for c := container.last; c != nil && c.open; c = container.last {
		container = c
		p.findNextNonspace()
		switch p.cont(container) {
		case 1:
			allMatched = false
		case 2:
			return
		}
		if !allMatched {
			container = container.parent
			break
		}
	}
	p.allClosed = container == p.oldtip
	p.lastMatched = container

	matchedLeaf := container.kind != kPara && container.kind != kTable && acceptsLines(container.kind)
	for !matchedLeaf {
		p.findNextNonspace()
		if !p.indented && !maybeSpecial(p.peek(p.nextNonspace)) {
			p.advanceNextNonspace()
			break
		}
		res := 0
		for _, start := range blockStarts {
			if res = start(p, container); res != 0 {
				container = p.tip
				break
			}
		}
		if res == 0 {
			p.advanceNextNonspace()
			break
		}
		if res == 2 {
			matchedLeaf = true
		}
	}

	if !p.allClosed && !p.blank && p.tip.kind == kPara {
		p.addLine() // lazy paragraph continuation
		return
	}
	p.closeUnmatchedBlocks()
	if p.blank && container.last != nil {
		container.last.lastLineBlank = true
	}
	t := container.kind
	lastLineBlank := p.blank && !(t == kQuote || (t == kCode && container.fenced) ||
		(t == kItem && container.first == nil && container.line == p.lineNo))
	for c := container; c != nil; c = c.parent {
		c.lastLineBlank = lastLineBlank
	}
	if acceptsLines(t) {
		p.addLine()
		if t == kHTML && container.htmlType >= 1 && container.htmlType <= 5 &&
			htmlBlockClose[container.htmlType].MatchString(p.line[p.offset:]) {
			p.finalize(container, p.lineNo)
		}
	} else if p.offset < len(ln) && !p.blank {
		p.addChild(kPara, p.offset)
		p.advanceNextNonspace()
		p.addLine()
	}
}

func (p *parser) finish() {
	for p.tip != nil {
		p.finalize(p.tip, p.lineNo)
	}
}

func maybeSpecial(c int) bool {
	return c >= 0 && strings.IndexByte("#`~*+_=<>0123456789-|:", byte(c)) >= 0
}

var htmlBlockOpen = []*regexp.Regexp{
	nil,
	regexp.MustCompile(`(?i)^<(?:script|pre|textarea|style)(?:\s|>|$)`),
	regexp.MustCompile(`^<!--`),
	regexp.MustCompile(`^<[?]`),
	regexp.MustCompile(`^<![A-Za-z]`),
	regexp.MustCompile(`^<!\[CDATA\[`),
	regexp.MustCompile(`(?i)^<[/]?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[123456]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?:\s|[/]?[>]|$)`),
	regexp.MustCompile(`(?i)^(?:` + openTag + `|` + closeTag + `)\s*$`),
}

var htmlBlockClose = []*regexp.Regexp{
	nil,
	regexp.MustCompile(`(?i)</(?:script|pre|textarea|style)>`),
	regexp.MustCompile(`-->`),
	regexp.MustCompile(`\?>`),
	regexp.MustCompile(`>`),
	regexp.MustCompile(`\]\]>`),
}

var blockStarts = []func(p *parser, c *node) int{
	tableStart, // before lists and setext headings: "- | -" and "--|--" are delimiter rows
	quoteStart,
	atxStart,
	fenceStart,
	htmlStart,
	setextStart,
	hrStart,
	listStart,
	indentedStart,
}

func quoteStart(p *parser, _ *node) int {
	if p.indented || p.peek(p.nextNonspace) != '>' {
		return 0
	}
	p.advanceNextNonspace()
	p.advanceOffset(1, false)
	if isSpaceTab(p.peek(p.offset)) {
		p.advanceOffset(1, true)
	}
	p.closeUnmatchedBlocks()
	p.addChild(kQuote, p.nextNonspace)
	return 1
}

func atxStart(p *parser, _ *node) int {
	if p.indented {
		return 0
	}
	s := p.line[p.nextNonspace:]
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n < 1 || n > 6 || (n < len(s) && s[n] != ' ' && s[n] != '\t') {
		return 0
	}
	m := n
	for m < len(s) && (s[m] == ' ' || s[m] == '\t') {
		m++
	}
	p.advanceNextNonspace()
	p.advanceOffset(m, false)
	p.closeUnmatchedBlocks()
	h := p.addChild(kHeading, p.nextNonspace)
	h.level = n
	h.content = []byte(stripClosingHashes(p.line[p.offset:]))
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

// stripClosingHashes removes an ATX heading's optional closing sequence.
func stripClosingHashes(s string) string {
	t := strings.TrimRight(s, " \t")
	i := len(t)
	for i > 0 && t[i-1] == '#' {
		i--
	}
	if i == len(t) {
		return s
	}
	if i == 0 {
		return ""
	}
	if t[i-1] == ' ' || t[i-1] == '\t' {
		return strings.TrimRight(t[:i], " \t")
	}
	return s
}

func fenceStart(p *parser, _ *node) int {
	if p.indented {
		return 0
	}
	s := p.line[p.nextNonspace:]
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return 0
	}
	ch := s[0]
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 || (ch == '`' && strings.IndexByte(s[n:], '`') >= 0) {
		return 0
	}
	p.closeUnmatchedBlocks()
	c := p.addChild(kCode, p.nextNonspace)
	c.fenced, c.fenceLen, c.fenceChar, c.fenceOff = true, n, ch, p.indent
	p.advanceNextNonspace()
	p.advanceOffset(n, false)
	return 2
}

func htmlStart(p *parser, c *node) int {
	if p.indented || p.peek(p.nextNonspace) != '<' {
		return 0
	}
	s := p.line[p.nextNonspace:]
	for t := 1; t <= 7; t++ {
		if htmlBlockOpen[t].MatchString(s) &&
			(t < 7 || (c.kind != kPara && !(!p.allClosed && !p.blank && p.tip.kind == kPara))) {
			p.closeUnmatchedBlocks()
			b := p.addChild(kHTML, p.offset) // the indentation stays part of the block
			b.htmlType = t
			return 2
		}
	}
	return 0
}

func setextStart(p *parser, c *node) int {
	if p.indented || c.kind != kPara {
		return 0
	}
	s := strings.TrimRight(p.line[p.nextNonspace:], " \t")
	if s == "" || (strings.Trim(s, "=") != "" && strings.Trim(s, "-") != "") {
		return 0
	}
	p.closeUnmatchedBlocks()
	for len(c.content) > 0 && c.content[0] == '[' {
		n := p.in.parseReference(string(c.content))
		if n == 0 {
			break
		}
		c.content = c.content[n:]
	}
	if len(c.content) == 0 {
		return 0
	}
	h := newNode(kHeading)
	h.open, h.line, h.content, h.level = true, c.line, c.content, 2
	if s[0] == '=' {
		h.level = 1
	}
	c.insertAfter(h)
	c.unlink()
	p.tip = h
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func hrStart(p *parser, _ *node) int {
	if p.indented || !isThematicBreak(p.line[p.nextNonspace:]) {
		return 0
	}
	p.closeUnmatchedBlocks()
	p.addChild(kHR, p.nextNonspace)
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func isThematicBreak(s string) bool {
	if s == "" || (s[0] != '*' && s[0] != '-' && s[0] != '_') {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case s[0]:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

func listStart(p *parser, c *node) int {
	if p.indented && c.kind != kList {
		return 0
	}
	d := p.parseListMarker(c)
	if d == nil {
		return 0
	}
	p.closeUnmatchedBlocks()
	if p.tip.kind != kList || !listsMatch(p.tip.list, d) {
		l := p.addChild(kList, p.nextNonspace)
		l.list = d
	}
	it := p.addChild(kItem, p.nextNonspace)
	it.list = d
	return 1
}

func listsMatch(a, b *listData) bool {
	return a != nil && a.ordered == b.ordered && a.delim == b.delim && a.bullet == b.bullet
}

func (p *parser) parseListMarker(c *node) *listData {
	if p.indent >= 4 {
		return nil
	}
	rest := p.line[p.nextNonspace:]
	d := &listData{markerOff: p.indent, tight: true}
	n := 0
	switch {
	case rest != "" && (rest[0] == '*' || rest[0] == '+' || rest[0] == '-'):
		d.bullet, n = rest[0], 1
	default:
		for n < len(rest) && n < 10 && rest[n] >= '0' && rest[n] <= '9' {
			n++
		}
		if n == 0 || n > 9 || n >= len(rest) || (rest[n] != '.' && rest[n] != ')') {
			return nil
		}
		start := 0
		for _, ch := range rest[:n] {
			start = start*10 + int(ch-'0')
		}
		if c.kind == kPara && start != 1 {
			return nil
		}
		d.ordered, d.start, d.delim = true, start, rest[n]
		n++
	}
	next := p.peek(p.nextNonspace + n)
	if next != -1 && next != '\t' && next != ' ' {
		return nil
	}
	if c.kind == kPara && strings.Trim(p.line[p.nextNonspace+n:], " \t") == "" {
		return nil // an empty item cannot interrupt a paragraph
	}
	p.advanceNextNonspace()
	p.advanceOffset(n, true)
	startCol, startOff := p.column, p.offset
	for {
		p.advanceOffset(1, true)
		if p.column-startCol >= 5 || !isSpaceTab(p.peek(p.offset)) {
			break
		}
	}
	blankItem := p.peek(p.offset) == -1
	after := p.column - startCol
	if after >= 5 || after < 1 || blankItem {
		d.padding = n + 1
		p.column, p.offset = startCol, startOff
		if isSpaceTab(p.peek(p.offset)) {
			p.advanceOffset(1, true)
		}
	} else {
		d.padding = n + after
	}
	return d
}

func indentedStart(p *parser, _ *node) int {
	if !p.indented || p.tip.kind == kPara || p.blank {
		return 0
	}
	p.advanceOffset(4, true)
	p.closeUnmatchedBlocks()
	p.addChild(kCode, p.offset)
	return 2
}
