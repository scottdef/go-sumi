package html

import (
	"fmt"
	"io"
	"strings"
)

// Parse reads a whole document. The tree always has the shape Document →
// html → (head, body), whatever the input left out. On ErrLimit the tree
// holds everything up to the limit.
func Parse(r io.Reader) (*Node, error) { return ParseLimits(r, Limits{}) }

// ParseLimits is Parse with explicit limits.
func ParseLimits(r io.Reader, l Limits) (*Node, error) {
	b := newBuilder(r, l)
	b.run()
	return b.doc, b.result()
}

// ParseFragment parses r as the contents of a body element, as a page's
// Markdown is, and returns that body.
func ParseFragment(r io.Reader) (*Node, error) {
	b := newBuilder(r, Limits{})
	b.ensureBody()
	b.run()
	return b.body, b.result()
}

type builder struct {
	z     *tokenizer
	lim   Limits
	nodes int
	full  bool // MaxNodes reached

	doc, html, head, body *Node
	stack                 []*Node // open elements; stack[0] is html
	inHead                bool    // between <head> and the first body content
}

func newBuilder(r io.Reader, l Limits) *builder {
	l = l.orDefault()
	b := &builder{z: newTokenizer(r, l.MaxBytes), lim: l}
	b.doc = &Node{Type: Document}
	return b
}

func (b *builder) result() error {
	switch {
	case b.z.err != nil:
		return fmt.Errorf("html: %w", b.z.err)
	case b.z.over || b.full:
		return ErrLimit
	}
	return nil
}

func (b *builder) newNode(t Type, tag, data string, attr []Attr) *Node {
	b.nodes++
	return &Node{Type: t, Tag: tag, Data: data, Attr: attr}
}

func (b *builder) run() {
	for !b.full {
		t := b.z.next()
		if t.kind == tEOF {
			break
		}
		b.token(t)
	}
	b.ensureBody()
}

func (b *builder) ensureHTML() {
	if b.html == nil {
		b.html = b.newNode(Element, "html", "", nil)
		b.doc.appendChild(b.html)
		b.stack = []*Node{b.html}
	}
}

func (b *builder) ensureHead() {
	b.ensureHTML()
	if b.head == nil {
		b.head = b.newNode(Element, "head", "", nil)
		b.html.appendChild(b.head)
	}
}

func (b *builder) ensureBody() {
	b.ensureHead()
	if b.body == nil {
		b.body = b.newNode(Element, "body", "", nil)
		b.html.appendChild(b.body)
		b.stack = []*Node{b.html, b.body}
		b.inHead = false
	}
}

func (b *builder) cur() *Node { return b.stack[len(b.stack)-1] }

func (b *builder) pop() { b.stack = b.stack[:len(b.stack)-1] }

// popTo pops up to and including the topmost element with one of tags.
func (b *builder) popTo(tags ...string) {
	for i := len(b.stack) - 1; i > 0; i-- {
		if b.stack[i].Is(tags...) {
			b.stack = b.stack[:i]
			return
		}
	}
}

var headOnly = set("base", "basefont", "bgsound", "link", "meta", "noframes", "script", "style", "template", "title")

func (b *builder) token(t token) {
	if b.nodes >= b.lim.MaxNodes {
		b.full = true
		return
	}
	if b.body == nil {
		if b.beforeBody(t) {
			return
		}
		b.ensureBody()
	}
	b.inBody(t)
}

// beforeBody handles a token that arrives before any body content, and
// reports whether it did.
func (b *builder) beforeBody(t token) bool {
	// Inside an open head element (title, style, noframes), its text and
	// its end tag belong to it.
	if len(b.stack) > 1 {
		switch {
		case t.kind == tText:
			b.cur().appendChild(b.newNode(Text, "", t.data, nil))
			return true
		case t.kind == tEnd && t.data == b.cur().Tag:
			b.pop()
			return true
		}
		b.stack = b.stack[:1]
	}
	switch t.kind {
	case tDoctype:
		if b.html == nil {
			b.doc.appendChild(b.newNode(Doctype, "", t.data, nil))
		}
		return true
	case tComment:
		if b.html == nil {
			b.doc.appendChild(b.newNode(Comment, "", t.data, nil))
		} else {
			b.into().appendChild(b.newNode(Comment, "", t.data, nil))
		}
		return true
	case tText:
		if strings.TrimLeft(t.data, " \t\n\f\r") == "" {
			return true
		}
		return false
	case tStart:
		switch {
		case t.data == "html":
			b.ensureHTML()
			mergeAttr(b.html, t.attr)
			return true
		case t.data == "head":
			b.ensureHead()
			b.inHead = true
			return true
		case headOnly[t.data]:
			b.ensureHead()
			b.element(b.head, t)
			return true
		}
		return false
	case tEnd:
		switch t.data {
		case "head":
			b.ensureHead()
			b.inHead = false
			return true
		case "html", "body", "br":
			return t.data != "br"
		}
		return true // stray end tags before the body are dropped
	}
	return false
}

// into is where a comment before the body goes.
func (b *builder) into() *Node {
	if b.inHead && b.head != nil {
		return b.head
	}
	return b.html
}

func mergeAttr(n *Node, attr []Attr) {
	for _, a := range attr {
		if _, ok := n.Get(a.Key); !ok {
			n.Attr = append(n.Attr, a)
		}
	}
}

// Element sets, from the spec's lists.
var (
	voidTags = set("area", "base", "basefont", "bgsound", "br", "col", "embed", "hr", "img", "input",
		"keygen", "link", "meta", "param", "source", "track", "wbr")
	closesP = set("address", "article", "aside", "blockquote", "center", "details", "dialog", "dir", "div",
		"dl", "fieldset", "figcaption", "figure", "footer", "header", "hgroup", "main", "menu", "nav", "ol",
		"p", "search", "section", "summary", "ul", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "listing",
		"form", "table", "hr", "xmp", "plaintext")
	headings = set("h1", "h2", "h3", "h4", "h5", "h6")
	special  = set("address", "applet", "area", "article", "aside", "base", "basefont", "bgsound",
		"blockquote", "body", "br", "button", "caption", "center", "col", "colgroup", "dd", "details", "dir",
		"div", "dl", "dt", "embed", "fieldset", "figcaption", "figure", "footer", "form", "frame", "frameset",
		"h1", "h2", "h3", "h4", "h5", "h6", "head", "header", "hgroup", "hr", "html", "iframe", "img", "input",
		"keygen", "li", "link", "listing", "main", "marquee", "menu", "meta", "nav", "noembed", "noframes",
		"object", "ol", "p", "param", "plaintext", "pre", "script", "search", "section", "select", "source",
		"style", "summary", "table", "tbody", "td", "template", "textarea", "tfoot", "th", "thead", "title",
		"tr", "track", "ul", "wbr", "xmp")
	impliedEnd   = set("dd", "dt", "li", "optgroup", "option", "p", "rb", "rp", "rt", "rtc")
	scopeBound   = set("applet", "caption", "html", "table", "td", "th", "marquee", "object", "template", "svg", "math")
	tableContext = set("table", "tbody", "thead", "tfoot", "tr")
	tableSection = set("tbody", "thead", "tfoot")
	rawTags      = map[string]rawKind{"script": rawText, "style": rawText, "xmp": rawText, "iframe": rawText,
		"noembed": rawText, "noframes": rawText, "title": rcdata, "textarea": rcdata, "plaintext": plaintext}
)

func set(tags ...string) map[string]bool {
	m := make(map[string]bool, len(tags))
	for _, t := range tags {
		m[t] = true
	}
	return m
}

// inScope reports whether an element with one of tags is open with no
// scope boundary above it. extra adds boundaries (button scope, list item
// scope); table scope passes onlyTable.
func (b *builder) inScope(extra map[string]bool, onlyTable bool, tags ...string) bool {
	for i := len(b.stack) - 1; i >= 0; i-- {
		n := b.stack[i]
		if n.Is(tags...) {
			return true
		}
		if onlyTable {
			if n.Is("html", "table", "template") {
				return false
			}
			continue
		}
		if scopeBound[n.Tag] || extra[n.Tag] {
			return false
		}
	}
	return false
}

var (
	buttonScope = set("button")
	listScope   = set("ol", "ul")
)

// impliedEnds pops elements whose end tags may be left out, except except.
func (b *builder) impliedEnds(except string) {
	for len(b.stack) > 2 {
		c := b.cur()
		if !impliedEnd[c.Tag] || c.Tag == except {
			return
		}
		b.pop()
	}
}

func (b *builder) closeP() {
	if b.inScope(buttonScope, false, "p") {
		b.impliedEnds("p")
		b.popTo("p")
	}
}

// inForeign reports whether the current node is inside svg or math, where
// HTML's implied-end rules don't apply.
func (b *builder) inForeign() bool {
	for i := len(b.stack) - 1; i > 1; i-- {
		if b.stack[i].Is("svg", "math") {
			return true
		}
	}
	return false
}

func (b *builder) inBody(t token) {
	switch t.kind {
	case tText:
		b.text(t.data)
	case tComment:
		b.cur().appendChild(b.newNode(Comment, "", t.data, nil))
	case tDoctype:
		// ignored in the body
	case tStart:
		b.start(t)
	case tEnd:
		b.end(t.data)
	}
}

// text appends s to the current node, foster-parenting it in front of a
// table if it isn't whitespace and the current node is part of one.
func (b *builder) text(s string) {
	parent, before := b.cur(), (*Node)(nil)
	if tableContext[parent.Tag] && strings.TrimLeft(s, " \t\n\f\r") != "" {
		parent, before = b.foster()
	}
	// The newline straight after <pre>, <listing> or <textarea> is dropped.
	if parent.LastChild == nil && parent.Is("pre", "listing", "textarea") && before == nil {
		s = strings.TrimPrefix(s, "\n")
		if s == "" {
			return
		}
	}
	prev := parent.LastChild
	if before != nil {
		prev = before.Prev
	}
	if prev != nil && prev.Type == Text {
		prev.Data += s
		return
	}
	parent.insertBefore(b.newNode(Text, "", s, nil), before)
}

// foster returns where content that doesn't belong in a table goes: just
// before the innermost open table.
func (b *builder) foster() (parent, before *Node) {
	for i := len(b.stack) - 1; i > 0; i-- {
		if t := b.stack[i]; t.Is("table") {
			if t.Parent != nil {
				return t.Parent, t
			}
			return b.stack[i-1], nil
		}
	}
	return b.cur(), nil
}

// element creates an element for t under parent and returns it. It opens
// it (pushes it) unless it is void, self-closing in foreign content, or
// the stack is at MaxDepth.
func (b *builder) element(parent *Node, t token) *Node {
	n := b.newNode(Element, t.data, "", t.attr)
	parent.appendChild(n)
	b.opened(n, t)
	return n
}

func (b *builder) opened(n *Node, t token) {
	if voidTags[n.Tag] || (t.selfClosing && b.inForeign()) || n.Is("svg", "math") && t.selfClosing {
		return
	}
	if k, ok := rawTags[n.Tag]; ok && !b.inForeign() {
		b.z.setRaw(n.Tag, k)
		if n.Tag == "script" {
			// glass never runs script, and keeps none of it.
			b.stack = append(b.stack, n)
			if tt := b.z.next(); tt.kind != tText {
				b.pop()
				b.token(tt)
				return
			}
			return
		}
	}
	if len(b.stack) >= b.lim.MaxDepth {
		return
	}
	b.stack = append(b.stack, n)
}

// insert adds a start tag at the current node, or fosters it before the
// table when the current node is part of a table and tag isn't.
func (b *builder) insert(t token) *Node {
	parent := b.cur()
	if tableContext[parent.Tag] && !isTablePart(t.data) {
		p, before := b.foster()
		n := b.newNode(Element, t.data, "", t.attr)
		p.insertBefore(n, before)
		b.opened(n, t)
		return n
	}
	return b.element(parent, t)
}

func isTablePart(tag string) bool {
	switch tag {
	case "caption", "colgroup", "col", "tbody", "thead", "tfoot", "tr", "td", "th", "style", "script", "template", "form":
		return true
	}
	return false
}

func (b *builder) start(t token) {
	tag := t.data
	if b.inForeign() {
		b.insert(t)
		return
	}
	switch {
	case tag == "html":
		mergeAttr(b.html, t.attr)
		return
	case tag == "body":
		mergeAttr(b.body, t.attr)
		return
	case tag == "head", tag == "frameset", tag == "frame":
		return
	case tag == "image":
		t.data, tag = "img", "img"
	}

	// Inside a table, rows and cells close what came before and imply the
	// structure the markup left out.
	switch tag {
	case "caption", "colgroup":
		if b.inScope(nil, true, "table") {
			b.clearTo("table")
		}
		b.insert(t)
		return
	case "col":
		if b.inScope(nil, true, "table") {
			b.clearTo("table", "colgroup")
		}
		b.insert(t)
		return
	case "tbody", "thead", "tfoot":
		if b.inScope(nil, true, "table") {
			b.clearTo("table")
			b.insert(t)
			return
		}
	case "tr":
		if b.inScope(nil, true, "table") {
			b.closeCell()
			if b.inScope(nil, true, "tr") {
				b.popTo("tr")
			}
			b.clearTo("table", "tbody", "thead", "tfoot")
			if b.cur().Is("table") {
				b.insert(token{kind: tStart, data: "tbody"})
			}
			b.insert(t)
			return
		}
	case "td", "th":
		if b.inScope(nil, true, "table") {
			b.closeCell()
			b.clearTo("table", "tbody", "thead", "tfoot", "tr")
			if b.cur().Is("table") {
				b.insert(token{kind: tStart, data: "tbody"})
			}
			if tableSection[b.cur().Tag] {
				b.insert(token{kind: tStart, data: "tr"})
			}
			b.insert(t)
			return
		}
	case "table":
		if tableContext[b.cur().Tag] {
			b.popTo("table") // a table straight inside a table ends it
		} else {
			b.closeP()
		}
		b.insert(t)
		return
	}

	switch {
	case closesP[tag]:
		b.closeP()
		if headings[tag] && headings[b.cur().Tag] {
			b.pop()
		}
		if tag == "form" && b.inScope(nil, false, "form") {
			return
		}
	case tag == "li":
		b.closeListItem(set("li"))
		b.closeP()
	case tag == "dd" || tag == "dt":
		b.closeListItem(set("dd", "dt"))
		b.closeP()
	case tag == "a":
		if b.inScope(nil, false, "a") {
			b.popTo("a")
		}
	case tag == "button":
		if b.inScope(nil, false, "button") {
			b.impliedEnds("")
			b.popTo("button")
		}
	case tag == "option":
		if b.cur().Is("option") {
			b.pop()
		}
	case tag == "optgroup":
		if b.cur().Is("option") {
			b.pop()
		}
		if b.cur().Is("optgroup") {
			b.pop()
		}
	case tag == "rb" || tag == "rtc" || tag == "rp" || tag == "rt":
		if b.inScope(nil, false, "ruby") {
			except := ""
			if tag == "rt" || tag == "rp" {
				except = "rtc"
			}
			b.impliedEnds(except)
		}
	}
	b.insert(t)
}

// closeListItem closes an open li (or dd, dt) unless a special element
// other than address, div or p comes first.
func (b *builder) closeListItem(items map[string]bool) {
	for i := len(b.stack) - 1; i > 1; i-- {
		n := b.stack[i]
		if items[n.Tag] {
			b.impliedEnds(n.Tag)
			b.popTo(n.Tag)
			return
		}
		if special[n.Tag] && !n.Is("address", "div", "p") {
			return
		}
	}
}

// clearTo pops until the current node is one of tags (or html).
func (b *builder) clearTo(tags ...string) {
	for len(b.stack) > 2 && !b.cur().Is(tags...) && !b.cur().Is("template") {
		b.pop()
	}
}

func (b *builder) closeCell() {
	if b.inScope(nil, true, "td", "th") {
		b.impliedEnds("")
		b.popTo("td", "th")
	}
}

func (b *builder) end(tag string) {
	if b.inForeign() {
		b.genericEnd(tag)
		return
	}
	switch {
	case tag == "body" || tag == "html" || tag == "head":
		return
	case tag == "br":
		b.insert(token{kind: tStart, data: "br"})
	case tag == "p":
		if !b.inScope(buttonScope, false, "p") {
			b.insert(token{kind: tStart, data: "p"})
		}
		b.closeP()
	case tag == "li":
		if b.inScope(listScope, false, "li") {
			b.impliedEnds("li")
			b.popTo("li")
		}
	case tag == "dd" || tag == "dt":
		if b.inScope(nil, false, tag) {
			b.impliedEnds(tag)
			b.popTo(tag)
		}
	case headings[tag]:
		if b.inScope(nil, false, "h1", "h2", "h3", "h4", "h5", "h6") {
			b.impliedEnds("")
			b.popTo("h1", "h2", "h3", "h4", "h5", "h6")
		}
	case tag == "table" || tag == "tbody" || tag == "thead" || tag == "tfoot" || tag == "tr" || tag == "td" || tag == "th" || tag == "caption" || tag == "colgroup":
		if b.inScope(nil, true, tag) {
			b.impliedEnds("")
			b.popTo(tag)
		}
	case closesP[tag] || tag == "button" || tag == "applet" || tag == "marquee" || tag == "object":
		if b.inScope(nil, false, tag) {
			b.impliedEnds("")
			b.popTo(tag)
		}
	default:
		b.genericEnd(tag)
	}
}

// genericEnd is the spec's "any other end tag": close the nearest open
// element named tag, unless a special element is open above it.
func (b *builder) genericEnd(tag string) {
	for i := len(b.stack) - 1; i > 1; i-- {
		n := b.stack[i]
		if n.Tag == tag {
			b.stack = b.stack[:i]
			return
		}
		if special[n.Tag] && !b.inForeign() {
			return
		}
	}
}
