package md

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The inline parser keeps CommonMark's delimiter stack (emphasis and GFM
// strikethrough) and bracket stack (links and images).

const (
	tagName      = `[A-Za-z][A-Za-z0-9-]*`
	attrName     = `[a-zA-Z_:][a-zA-Z0-9:._-]*`
	attrValue    = `(?:[^"'=<>` + "`" + `\x00-\x20]+|'[^']*'|"[^"]*")`
	attribute    = `(?:\s+` + attrName + `(?:\s*=\s*` + attrValue + `)?)`
	openTag      = `<` + tagName + attribute + `*\s*/?>`
	closeTag     = `</` + tagName + `\s*[>]`
	htmlComment  = `<!-->|<!--->|<!--[\s\S]*?-->`
	procInstr    = `[<][?][\s\S]*?[?][>]`
	declaration  = `<![A-Za-z]+[^>]*>`
	cdata        = `<!\[CDATA\[[\s\S]*?\]\]>`
	escapable    = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"
	maxLabelSize = 999
)

var (
	reHTMLTag   = regexp.MustCompile(`^(?:` + openTag + `|` + closeTag + `|` + htmlComment + `|` + procInstr + `|` + declaration + `|` + cdata + `)`)
	reEmailLink = regexp.MustCompile(`^<([a-zA-Z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*)>`)
	reAutolink  = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9.+-]{1,31}:[^<>\x00-\x20]*>`)
	reEntity    = regexp.MustCompile(`^&(?:#[xX][0-9a-fA-F]{1,6}|#[0-9]{1,7}|[A-Za-z][A-Za-z0-9]{1,31});`)
)

type delim struct {
	cc                byte
	n, orig           int
	node              *node
	prev, next        *delim
	canOpen, canClose bool
}

type bracket struct {
	node         *node
	prev         *bracket
	prevDelim    *delim
	index        int
	image        bool
	active       bool
	bracketAfter bool
}

type inlineParser struct {
	s        string
	pos      int
	delims   *delim
	brackets *bracket
	refs     map[string]ref
}

func text(s string) *node { return &node{kind: kText, literal: s} }

func (p *inlineParser) peek() int {
	if p.pos < len(p.s) {
		return int(p.s[p.pos])
	}
	return -1
}

// parse fills b with the inlines of s.
func (p *inlineParser) parse(b *node, s string) {
	p.s, p.pos, p.delims, p.brackets = strings.Trim(s, " \t\n"), 0, nil, nil
	for p.parseInline(b) {
	}
	p.processEmphasis(nil)
}

func (p *inlineParser) parseInline(b *node) bool {
	c := p.peek()
	if c == -1 {
		return false
	}
	ok := false
	switch c {
	case '\n':
		ok = p.parseNewline(b)
	case '\\':
		ok = p.parseBackslash(b)
	case '`':
		ok = p.parseBackticks(b)
	case '*', '_', '~':
		ok = p.handleDelim(byte(c), b)
	case '[':
		p.pos++
		n := text("[")
		b.appendChild(n)
		p.addBracket(n, p.pos-1, false)
		ok = true
	case '!':
		ok = p.parseBang(b)
	case ']':
		ok = p.parseCloseBracket(b)
	case '<':
		ok = p.parseAutolink(b) || p.parseHTMLTag(b)
	case '&':
		ok = p.parseEntity(b)
	default:
		ok = p.parseString(b)
	}
	if !ok {
		p.pos++
		b.appendChild(text(string(rune(c))))
	}
	return true
}

// special marks the bytes where parseInline must look closer.
var special = func() (t [256]bool) {
	for _, c := range []byte("\n`[]\\!<&*_~") {
		t[c] = true
	}
	return
}()

func (p *inlineParser) parseString(b *node) bool {
	end := p.pos
	for end < len(p.s) && !special[p.s[end]] {
		end++
	}
	if end == p.pos {
		return false
	}
	b.appendChild(text(p.s[p.pos:end]))
	p.pos = end
	return true
}

func (p *inlineParser) parseNewline(b *node) bool {
	p.pos++
	if l := b.last; l != nil && l.kind == kText && strings.HasSuffix(l.literal, " ") {
		hard := strings.HasSuffix(l.literal, "  ")
		l.literal = strings.TrimRight(l.literal, " ")
		if hard {
			b.appendChild(&node{kind: kHard})
		} else {
			b.appendChild(&node{kind: kSoft})
		}
	} else {
		b.appendChild(&node{kind: kSoft})
	}
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++ // leading spaces of the next line
	}
	return true
}

func (p *inlineParser) parseBackslash(b *node) bool {
	p.pos++
	switch {
	case p.peek() == '\n':
		p.pos++
		b.appendChild(&node{kind: kHard})
	case p.pos < len(p.s) && strings.IndexByte(escapable, p.s[p.pos]) >= 0:
		b.appendChild(text(p.s[p.pos : p.pos+1]))
		p.pos++
	default:
		b.appendChild(text("\\"))
	}
	return true
}

func (p *inlineParser) parseBackticks(b *node) bool {
	start := p.pos
	for p.pos < len(p.s) && p.s[p.pos] == '`' {
		p.pos++
	}
	ticks := p.s[start:p.pos]
	after := p.pos
	for i := after; i < len(p.s); {
		j := strings.IndexByte(p.s[i:], '`')
		if j < 0 {
			break
		}
		j += i
		k := j
		for k < len(p.s) && p.s[k] == '`' {
			k++
		}
		if k-j == len(ticks) {
			c := strings.ReplaceAll(p.s[after:j], "\n", " ")
			if len(c) >= 2 && c[0] == ' ' && c[len(c)-1] == ' ' && strings.Trim(c, " ") != "" {
				c = c[1 : len(c)-1]
			}
			b.appendChild(&node{kind: kCodeSpan, literal: c})
			p.pos = k
			return true
		}
		i = k
	}
	p.pos = after
	b.appendChild(text(ticks))
	return true
}

func (p *inlineParser) parseAutolink(b *node) bool {
	rest := p.s[p.pos:]
	var dest, label string
	if m := reEmailLink.FindString(rest); m != "" {
		label = m[1 : len(m)-1]
		dest = normalizeURI("mailto:" + label)
	} else if m := reAutolink.FindString(rest); m != "" {
		label = m[1 : len(m)-1]
		dest = normalizeURI(label)
	} else {
		return false
	}
	p.pos += len(label) + 2
	l := newNode(kLink)
	l.dest = dest
	l.appendChild(text(label))
	b.appendChild(l)
	return true
}

func (p *inlineParser) parseHTMLTag(b *node) bool {
	m := reHTMLTag.FindString(p.s[p.pos:])
	if m == "" {
		return false
	}
	p.pos += len(m)
	b.appendChild(&node{kind: kRawHTML, literal: m})
	return true
}

func (p *inlineParser) parseEntity(b *node) bool {
	m := reEntity.FindString(p.s[p.pos:])
	if m == "" {
		return false
	}
	p.pos += len(m)
	b.appendChild(text(decodeEntity(m)))
	return true
}

func isUnicodeSpace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\f' || r == '\r' || unicode.Is(unicode.Zs, r)
}

func isPunct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// scanDelims measures the run of cc at pos and its flanking.
func (p *inlineParser) scanDelims(cc byte) (n int, canOpen, canClose bool) {
	start := p.pos
	for n = 0; start+n < len(p.s) && p.s[start+n] == cc; n++ {
	}
	before, after := '\n', '\n'
	if start > 0 {
		before, _ = utf8.DecodeLastRuneInString(p.s[:start])
	}
	if start+n < len(p.s) {
		after, _ = utf8.DecodeRuneInString(p.s[start+n:])
	}
	afterSpace, afterPunct := isUnicodeSpace(after), isPunct(after)
	beforeSpace, beforePunct := isUnicodeSpace(before), isPunct(before)
	left := !afterSpace && (!afterPunct || beforeSpace || beforePunct)
	right := !beforeSpace && (!beforePunct || afterSpace || afterPunct)
	if cc == '_' {
		return n, left && (!right || beforePunct), right && (!left || afterPunct)
	}
	return n, left, right
}

func (p *inlineParser) handleDelim(cc byte, b *node) bool {
	n, canOpen, canClose := p.scanDelims(cc)
	if n == 0 {
		return false
	}
	t := text(p.s[p.pos : p.pos+n])
	p.pos += n
	b.appendChild(t)
	if cc == '~' && n > 2 {
		return true // GFM: three or more tildes are never strikethrough
	}
	if canOpen || canClose {
		d := &delim{cc: cc, n: n, orig: n, node: t, prev: p.delims, canOpen: canOpen, canClose: canClose}
		if d.prev != nil {
			d.prev.next = d
		}
		p.delims = d
	}
	return true
}

func (p *inlineParser) removeDelim(d *delim) {
	if d.prev != nil {
		d.prev.next = d.next
	}
	if d.next == nil {
		p.delims = d.prev
	} else {
		d.next.prev = d.prev
	}
}

func (p *inlineParser) processEmphasis(bottom *delim) {
	var openersBottom [15]*delim
	for i := range openersBottom {
		openersBottom[i] = bottom
	}
	closer := p.delims
	for closer != nil && closer.prev != bottom {
		closer = closer.prev
	}
	for closer != nil {
		if !closer.canClose {
			closer = closer.next
			continue
		}
		var idx int
		switch closer.cc {
		case '_':
			idx = 2 + closer.orig%3
		case '*':
			idx = 8 + closer.orig%3
		case '~':
			idx = 14
		}
		if closer.canOpen && closer.cc != '~' {
			idx += 3
		}
		opener := closer.prev
		found := false
		for opener != nil && opener != bottom && opener != openersBottom[idx] {
			if closer.cc == '~' {
				if opener.cc == '~' && opener.canOpen && opener.orig == closer.orig {
					found = true
					break
				}
			} else {
				odd := (closer.canOpen || opener.canClose) && closer.orig%3 != 0 && (opener.orig+closer.orig)%3 == 0
				if opener.cc == closer.cc && opener.canOpen && !odd {
					found = true
					break
				}
			}
			opener = opener.prev
		}
		old := closer
		if !found {
			closer = closer.next
		} else {
			use := 1
			k := kEmph
			switch {
			case closer.cc == '~':
				use, k = closer.n, kDel
			case closer.n >= 2 && opener.n >= 2:
				use, k = 2, kStrong
			}
			oi, ci := opener.node, closer.node
			opener.n -= use
			closer.n -= use
			oi.literal = oi.literal[:len(oi.literal)-use]
			ci.literal = ci.literal[:len(ci.literal)-use]
			e := &node{kind: k}
			for t := oi.next; t != nil && t != ci; {
				nx := t.next
				e.appendChild(t)
				t = nx
			}
			oi.insertAfter(e)
			for d := closer.prev; d != nil && d != opener; {
				pv := d.prev
				p.removeDelim(d)
				d = pv
			}
			if opener.n == 0 {
				oi.unlink()
				p.removeDelim(opener)
			}
			if closer.n == 0 {
				ci.unlink()
				nx := closer.next
				p.removeDelim(closer)
				closer = nx
			}
		}
		if !found {
			openersBottom[idx] = old.prev
			if !old.canOpen {
				p.removeDelim(old)
			}
		}
	}
	for p.delims != nil && p.delims != bottom {
		p.removeDelim(p.delims)
	}
}

func (p *inlineParser) addBracket(n *node, index int, image bool) {
	if p.brackets != nil {
		p.brackets.bracketAfter = true
	}
	p.brackets = &bracket{node: n, prev: p.brackets, prevDelim: p.delims, index: index, image: image, active: true}
}

func (p *inlineParser) parseBang(b *node) bool {
	start := p.pos
	p.pos++
	if p.peek() == '[' {
		p.pos++
		n := text("![")
		b.appendChild(n)
		p.addBracket(n, start+1, true)
	} else {
		b.appendChild(text("!"))
	}
	return true
}

func (p *inlineParser) spnl() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
	if p.peek() == '\n' {
		p.pos++
		for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
			p.pos++
		}
	}
}

func (p *inlineParser) parseCloseBracket(b *node) bool {
	p.pos++
	start := p.pos
	op := p.brackets
	if op == nil {
		b.appendChild(text("]"))
		return true
	}
	if !op.active {
		b.appendChild(text("]"))
		p.brackets = op.prev
		return true
	}
	var dest, title string
	matched := false
	save := p.pos
	if p.peek() == '(' {
		p.pos++
		p.spnl()
		if d, ok := p.parseLinkDestination(); ok {
			dest = d
			beforeTitle := p.pos
			p.spnl()
			if p.pos > beforeTitle {
				if t, ok := p.parseLinkTitle(); ok {
					title = t
				}
			}
			p.spnl()
			if p.peek() == ')' {
				p.pos++
				matched = true
			}
		}
		if !matched {
			p.pos = save
		}
	}
	if !matched {
		before := p.pos
		n := p.parseLinkLabel()
		var label string
		switch {
		case n > 2:
			label = p.s[before : before+n]
		case !op.bracketAfter:
			label = p.s[op.index:start] // [foo] or [foo][]: the text is the label
		}
		if n == 0 {
			p.pos = save
		}
		if label != "" {
			if r, ok := p.refs[normalizeLabel(label)]; ok {
				dest, title, matched = r.dest, r.title, true
			}
		}
	}
	if !matched {
		p.brackets = op.prev
		p.pos = start
		b.appendChild(text("]"))
		return true
	}
	k := kLink
	if op.image {
		k = kImage
	}
	l := newNode(k)
	l.dest, l.title = dest, title
	for t := op.node.next; t != nil; {
		nx := t.next
		l.appendChild(t)
		t = nx
	}
	b.appendChild(l)
	p.processEmphasis(op.prevDelim)
	p.brackets = op.prev
	op.node.unlink()
	if !op.image { // no links in links
		for o := p.brackets; o != nil; o = o.prev {
			if !o.image {
				o.active = false
			}
		}
	}
	return true
}

// parseLinkDestination reads <…> or a bare destination with balanced
// parentheses, and returns it unescaped and percent-encoded.
func (p *inlineParser) parseLinkDestination() (string, bool) {
	if p.peek() == '<' {
		for i := p.pos + 1; i < len(p.s); i++ {
			switch p.s[i] {
			case '\\':
				if i+1 < len(p.s) && strings.IndexByte(escapable, p.s[i+1]) >= 0 {
					i++
				}
			case '>':
				d := p.s[p.pos+1 : i]
				p.pos = i + 1
				return normalizeURI(unescapeString(d)), true
			case '<', '\n':
				return "", false
			}
		}
		return "", false
	}
	start, parens := p.pos, 0
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		switch {
		case c == '\\' && p.pos+1 < len(p.s) && strings.IndexByte(escapable, p.s[p.pos+1]) >= 0:
			p.pos += 2
			continue
		case c == '(':
			parens++
		case c == ')':
			if parens < 1 {
				goto done
			}
			parens--
		case c <= ' ' || c == 0x7f:
			goto done
		}
		p.pos++
	}
done:
	if (p.pos == start && p.peek() != ')') || parens != 0 {
		p.pos = start
		return "", false
	}
	return normalizeURI(unescapeString(p.s[start:p.pos])), true
}

func (p *inlineParser) parseLinkTitle() (string, bool) {
	if p.pos >= len(p.s) {
		return "", false
	}
	open := p.s[p.pos]
	closer := open
	switch open {
	case '"', '\'':
	case '(':
		closer = ')'
	default:
		return "", false
	}
	for i := p.pos + 1; i < len(p.s); i++ {
		c := p.s[i]
		switch {
		case c == '\\' && i+1 < len(p.s):
			i++
		case c == closer:
			t := p.s[p.pos+1 : i]
			p.pos = i + 1
			return unescapeString(t), true
		case open == '(' && c == '(':
			return "", false
		}
	}
	return "", false
}

// parseLinkLabel returns the length of the [label] at pos, or 0.
func (p *inlineParser) parseLinkLabel() int {
	if p.peek() != '[' {
		return 0
	}
	for i := p.pos + 1; i < len(p.s) && i-p.pos <= maxLabelSize+1; i++ {
		switch p.s[i] {
		case '\\':
			i++
		case '[':
			return 0
		case ']':
			n := i + 1 - p.pos
			p.pos = i + 1
			return n
		}
	}
	return 0
}

// parseReference consumes one link reference definition at the start of s
// and records it (the first definition of a label wins). It returns the
// bytes consumed, or 0.
func (p *inlineParser) parseReference(s string) int {
	p.s, p.pos = s, 0
	n := p.parseLinkLabel()
	if n == 0 {
		return 0
	}
	label := s[:n]
	if p.peek() != ':' {
		return 0
	}
	p.pos++
	p.spnl()
	dest, ok := p.parseLinkDestination()
	if !ok {
		return 0
	}
	beforeTitle := p.pos
	p.spnl()
	title, hasTitle := "", false
	if p.pos != beforeTitle {
		title, hasTitle = p.parseLinkTitle()
	}
	if !hasTitle {
		p.pos = beforeTitle
	}
	if !p.atLineEnd() {
		if !hasTitle {
			return 0
		}
		title, p.pos = "", beforeTitle // drop the title, keep the definition if the destination ends its line
		if !p.atLineEnd() {
			return 0
		}
	}
	key := normalizeLabel(label)
	if key == "" {
		return 0
	}
	if _, dup := p.refs[key]; !dup {
		p.refs[key] = ref{dest, title}
	}
	return p.pos
}

func (p *inlineParser) atLineEnd() bool {
	i := p.pos
	for i < len(p.s) && (p.s[i] == ' ' || p.s[i] == '\t') {
		i++
	}
	if i == len(p.s) {
		p.pos = i
		return true
	}
	if p.s[i] == '\n' {
		p.pos = i + 1
		return true
	}
	return false
}

// normalizeLabel case-folds and collapses whitespace, so [Foo  Bar] finds [foo bar].
func normalizeLabel(l string) string {
	l = strings.TrimSpace(l[1 : len(l)-1])
	l = strings.Join(strings.FieldsFunc(l, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }), " ")
	return strings.ReplaceAll(strings.ToUpper(strings.ToLower(l)), "ß", "SS")
}
