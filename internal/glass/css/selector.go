package css

import (
	"strings"

	"sumi/internal/glass/html"
)

// Selector is one complex selector: compounds joined by combinators, left
// to right, matched right to left.
type Selector struct {
	parts []compound
	combs []byte // combs[i] joins parts[i] and parts[i+1]: ' ', '>', '+', '~'
	// Specificity packs (ids, classes, types) as a<<16 | b<<8 | c.
	Specificity uint32
}

type compound struct {
	tag     string // "" or "*" matches any
	ids     []string
	classes []string
	attrs   []attrSel
	pseudo  []pseudo
}

type attrSel struct {
	name, op, val string // op: "" (presence), "=", "~=", "|=", "^=", "$=", "*="
	fold          bool   // the i flag
}

type pseudo struct {
	name string
	a, b int        // nth-*: an+b
	list []Selector // :not, :is, :where
}

// maxNest bounds :not(:is(:not(...))) recursion in a hostile sheet.
const maxNest = 8

func parseSelectors(t []Token) ([]Selector, bool) { return parseSelectorList(t, 0) }

func parseSelectorList(t []Token, nest int) ([]Selector, bool) {
	if nest > maxNest {
		return nil, false
	}
	var out []Selector
	for _, part := range splitCommas(t) {
		s, ok := parseComplex(trimWS(part), nest)
		if !ok {
			return nil, false // one bad selector drops the whole rule
		}
		out = append(out, s)
	}
	return out, len(out) > 0
}

func parseComplex(t []Token, nest int) (Selector, bool) {
	var s Selector
	i := 0
	for {
		c, n, ok := parseCompound(t[i:], nest)
		if !ok {
			return s, false
		}
		s.parts = append(s.parts, c)
		i += n
		// A combinator, possibly just whitespace.
		ws := false
		for i < len(t) && t[i].Kind == Whitespace {
			i, ws = i+1, true
		}
		if i >= len(t) {
			break
		}
		comb := byte(' ')
		if t[i].Kind == Delim && (t[i].Value == ">" || t[i].Value == "+" || t[i].Value == "~") {
			comb = t[i].Value[0]
			i++
			for i < len(t) && t[i].Kind == Whitespace {
				i++
			}
		} else if !ws {
			return s, false
		}
		if i >= len(t) {
			return s, false // a trailing combinator
		}
		s.combs = append(s.combs, comb)
	}
	var a, b, c uint32
	for _, p := range s.parts {
		pa, pb, pc := p.specificity()
		a, b, c = a+pa, b+pb, c+pc
	}
	s.Specificity = min(a, 255)<<16 | min(b, 255)<<8 | min(c, 255)
	return s, true
}

func (c compound) specificity() (a, b, cc uint32) {
	a = uint32(len(c.ids))
	b = uint32(len(c.classes) + len(c.attrs))
	if c.tag != "" && c.tag != "*" {
		cc = 1
	}
	for _, p := range c.pseudo {
		switch {
		case strings.HasPrefix(p.name, "::"):
			cc++ // a pseudo-element counts as a type
		case p.name == "where":
		case p.name == "not", p.name == "is":
			// The most specific selector in the argument counts.
			var best uint32
			for _, s := range p.list {
				best = max(best, s.Specificity)
			}
			a, b, cc = a+best>>16, b+best>>8&0xff, cc+best&0xff
		default:
			b++
		}
	}
	return
}

// parseCompound parses one compound selector at the start of t and
// returns how many tokens it used.
func parseCompound(t []Token, nest int) (compound, int, bool) {
	var c compound
	i := 0
	if i < len(t) {
		switch {
		case t[i].Kind == Ident:
			c.tag = strings.ToLower(t[i].Value)
			i++
		case t[i].Kind == Delim && t[i].Value == "*":
			c.tag = "*"
			i++
		}
	}
	for i < len(t) {
		switch x := t[i]; {
		case x.Kind == Hash && x.ID:
			c.ids = append(c.ids, x.Value)
			i++
		case x.Kind == Delim && x.Value == "." && i+1 < len(t) && t[i+1].Kind == Ident:
			c.classes = append(c.classes, t[i+1].Value)
			i += 2
		case x.Kind == LBracket:
			j := i + 1
			for j < len(t) && t[j].Kind != RBracket {
				j++
			}
			if j >= len(t) {
				return c, 0, false
			}
			a, ok := parseAttr(trimWS(t[i+1 : j]))
			if !ok {
				return c, 0, false
			}
			c.attrs = append(c.attrs, a)
			i = j + 1
		case x.Kind == Colon:
			p, n, ok := parsePseudo(t[i:], nest)
			if !ok {
				return c, 0, false
			}
			c.pseudo = append(c.pseudo, p)
			i += n
		default:
			return c, i, i > 0
		}
	}
	return c, i, i > 0
}

func parseAttr(t []Token) (attrSel, bool) {
	if len(t) == 0 || t[0].Kind != Ident {
		return attrSel{}, false
	}
	a := attrSel{name: strings.ToLower(t[0].Value)}
	rest := trimWS(t[1:])
	if len(rest) == 0 {
		return a, true
	}
	switch {
	case rest[0].Kind == Delim && rest[0].Value == "=":
		a.op, rest = "=", rest[1:]
	case len(rest) > 1 && rest[0].Kind == Delim && strings.Contains("~|^$*", rest[0].Value) && rest[1].Kind == Delim && rest[1].Value == "=":
		a.op, rest = rest[0].Value+"=", rest[2:]
	default:
		return a, false
	}
	rest = trimWS(rest)
	if len(rest) == 0 || rest[0].Kind != Ident && rest[0].Kind != String {
		return a, false
	}
	a.val = rest[0].Value
	rest = trimWS(rest[1:])
	if len(rest) == 1 && rest[0].Kind == Ident && strings.EqualFold(rest[0].Value, "i") {
		a.fold, rest = true, nil
	} else if len(rest) == 1 && rest[0].Kind == Ident && strings.EqualFold(rest[0].Value, "s") {
		rest = nil
	}
	return a, len(rest) == 0
}

// knownPseudo are the pseudo-classes glass evaluates. Others (:hover,
// :focus, :visited...) never match: glass has no pointer, focus or
// history, so a page in that state never exists.
var knownPseudo = set("first-child", "last-child", "only-child", "first-of-type", "last-of-type",
	"only-of-type", "root", "empty", "link", "any-link", "checked", "disabled", "enabled",
	"hover", "focus", "active", "visited", "focus-within", "focus-visible", "target")

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func parsePseudo(t []Token, nest int) (pseudo, int, bool) {
	// t[0] is the colon. A second colon makes a pseudo-element, which
	// glass doesn't generate, so such a selector is kept but never matches.
	i := 1
	element := false
	if i < len(t) && t[i].Kind == Colon {
		element, i = true, i+1
	}
	if i >= len(t) {
		return pseudo{}, 0, false
	}
	switch x := t[i]; x.Kind {
	case Ident:
		name := strings.ToLower(x.Value)
		switch name {
		case "before", "after", "first-line", "first-letter":
			element = true
		}
		if element {
			return pseudo{name: "::" + name}, i + 1, true
		}
		if !knownPseudo[name] {
			return pseudo{name: "?" + name}, i + 1, true
		}
		return pseudo{name: name}, i + 1, true
	case Function:
		j, depth := i+1, 1
		for j < len(t) && depth > 0 {
			switch t[j].Kind {
			case Function, LParen:
				depth++
			case RParen:
				depth--
			}
			j++
		}
		if depth != 0 {
			return pseudo{}, 0, false
		}
		args := trimWS(t[i+1 : j-1])
		name := x.Value
		switch name {
		case "not", "is", "where", "matches":
			list, ok := parseSelectorList(args, nest+1)
			if !ok {
				return pseudo{}, 0, false
			}
			if name == "matches" {
				name = "is"
			}
			return pseudo{name: name, list: list}, j, true
		case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
			a, b, ok := parseNth(args)
			if !ok {
				return pseudo{}, 0, false
			}
			return pseudo{name: name, a: a, b: b}, j, true
		}
		return pseudo{name: "?" + name}, j, true
	}
	return pseudo{}, 0, false
}

// parseNth parses an+b (CSS Syntax §6), with odd and even.
func parseNth(t []Token) (a, b int, ok bool) {
	var s strings.Builder
	for _, x := range t {
		if x.Kind != Whitespace {
			s.WriteString(x.String())
		}
	}
	v := strings.ToLower(s.String())
	switch v {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	n := strings.IndexByte(v, 'n')
	if n < 0 {
		b, ok = atoi(v)
		return 0, b, ok
	}
	switch as := v[:n]; as {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		if a, ok = atoi(as); !ok {
			return 0, 0, false
		}
	}
	if rest := v[n+1:]; rest != "" {
		if b, ok = atoi(rest); !ok {
			return 0, 0, false
		}
	}
	return a, b, true
}

func atoi(s string) (int, bool) {
	neg := false
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	}
	if s == "" || len(s) > 6 {
		return 0, false
	}
	n := 0
	for _, c := range []byte(s) {
		if !isDigit(c) {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

// Match reports whether s matches element n.
func (s *Selector) Match(n *html.Node) bool {
	return s.matchAt(n, len(s.parts)-1)
}

func (s *Selector) matchAt(n *html.Node, k int) bool {
	if !s.parts[k].match(n) {
		return false
	}
	if k == 0 {
		return true
	}
	switch s.combs[k-1] {
	case '>':
		p := parentElement(n)
		return p != nil && s.matchAt(p, k-1)
	case '+':
		p := prevElement(n)
		return p != nil && s.matchAt(p, k-1)
	case '~':
		for p := prevElement(n); p != nil; p = prevElement(p) {
			if s.matchAt(p, k-1) {
				return true
			}
		}
	default:
		for p := parentElement(n); p != nil; p = parentElement(p) {
			if s.matchAt(p, k-1) {
				return true
			}
		}
	}
	return false
}

func parentElement(n *html.Node) *html.Node {
	if p := n.Parent; p != nil && p.Type == html.Element {
		return p
	}
	return nil
}

func prevElement(n *html.Node) *html.Node {
	for p := n.Prev; p != nil; p = p.Prev {
		if p.Type == html.Element {
			return p
		}
	}
	return nil
}

func nextElement(n *html.Node) *html.Node {
	for p := n.Next; p != nil; p = p.Next {
		if p.Type == html.Element {
			return p
		}
	}
	return nil
}

func (c *compound) match(n *html.Node) bool {
	if n.Type != html.Element || c.tag != "" && c.tag != "*" && c.tag != n.Tag {
		return false
	}
	for _, id := range c.ids {
		if v, _ := n.Get("id"); v != id {
			return false
		}
	}
	if len(c.classes) > 0 {
		cls, _ := n.Get("class")
		f := strings.Fields(cls)
		for _, want := range c.classes {
			found := false
			for _, have := range f {
				if have == want {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	for _, a := range c.attrs {
		if !a.match(n) {
			return false
		}
	}
	for i := range c.pseudo {
		if !c.pseudo[i].match(n) {
			return false
		}
	}
	return true
}

func (a attrSel) match(n *html.Node) bool {
	v, ok := n.Get(a.name)
	if !ok {
		return false
	}
	want := a.val
	if a.fold {
		v, want = strings.ToLower(v), strings.ToLower(want)
	}
	switch a.op {
	case "":
		return true
	case "=":
		return v == want
	case "~=":
		for _, f := range strings.Fields(v) {
			if f == want {
				return true
			}
		}
		return false
	case "|=":
		return v == want || strings.HasPrefix(v, want+"-")
	case "^=":
		return want != "" && strings.HasPrefix(v, want)
	case "$=":
		return want != "" && strings.HasSuffix(v, want)
	case "*=":
		return want != "" && strings.Contains(v, want)
	}
	return false
}

func (p *pseudo) match(n *html.Node) bool {
	switch p.name {
	case "first-child":
		return prevElement(n) == nil
	case "last-child":
		return nextElement(n) == nil
	case "only-child":
		return prevElement(n) == nil && nextElement(n) == nil
	case "first-of-type", "last-of-type", "only-of-type":
		first, last := true, true
		for q := prevElement(n); q != nil; q = prevElement(q) {
			if q.Tag == n.Tag {
				first = false
			}
		}
		for q := nextElement(n); q != nil; q = nextElement(q) {
			if q.Tag == n.Tag {
				last = false
			}
		}
		return p.name == "first-of-type" && first || p.name == "last-of-type" && last || p.name == "only-of-type" && first && last
	case "root":
		return n.Parent != nil && n.Parent.Type == html.Document
	case "empty":
		for c := n.FirstChild; c != nil; c = c.Next {
			if c.Type == html.Element || c.Type == html.Text && c.Data != "" {
				return false
			}
		}
		return true
	case "link", "any-link":
		_, ok := n.Get("href")
		return ok && n.Is("a", "area")
	case "checked":
		_, ok := n.Get("checked")
		return ok && n.Is("input")
	case "disabled", "enabled":
		_, ok := n.Get("disabled")
		form := n.Is("input", "button", "select", "textarea")
		return form && ok == (p.name == "disabled")
	case "not":
		for i := range p.list {
			if p.list[i].Match(n) {
				return false
			}
		}
		return true
	case "is", "where":
		for i := range p.list {
			if p.list[i].Match(n) {
				return true
			}
		}
		return false
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		idx := 1
		step := prevElement
		if strings.Contains(p.name, "last") {
			step = nextElement
		}
		for q := step(n); q != nil; q = step(q) {
			if !strings.HasSuffix(p.name, "of-type") || q.Tag == n.Tag {
				idx++
			}
		}
		return nth(p.a, p.b, idx)
	}
	return false // hover, focus, visited, unknown, pseudo-elements
}

// nth reports whether idx = a*k + b for some integer k ≥ 0.
func nth(a, b, idx int) bool {
	if a == 0 {
		return idx == b
	}
	d := idx - b
	return d%a == 0 && d/a >= 0
}
