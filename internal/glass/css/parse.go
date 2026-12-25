package css

import "strings"

// Decl is one declaration: a lower-case property name and its value.
type Decl struct {
	Name      string
	Value     []Token // whitespace trimmed at both ends, !important removed
	Important bool

	long []longVal // the longhands it sets, validated when parsed
}

type longVal struct {
	p prop
	v []Token
}

// Rule is a style rule: the selectors that pick elements and the
// declarations they get. Media is the list of @media conditions it sits
// inside, all of which must hold.
type Rule struct {
	Selectors []Selector
	Decls     []Decl
	Media     []MediaList
}

// Sheet is a parsed stylesheet.
type Sheet struct {
	Rules []Rule
	Media MediaList // from a <style media> or <link media>; empty is all
}

// MaxSheetBytes and MaxRules bound one stylesheet's cost; the rest of a
// longer sheet is ignored.
const (
	MaxSheetBytes = 1 << 20
	MaxRules      = 20000
)

// ParseSheet parses a stylesheet. It never fails: invalid rules and
// declarations are dropped, as CSS error recovery says.
func ParseSheet(s string) *Sheet {
	if len(s) > MaxSheetBytes {
		s = s[:MaxSheetBytes]
	}
	p := &parser{toks: Tokenize(s)}
	sh := &Sheet{}
	p.rules(sh, nil, true)
	return sh
}

// ParseInline parses the declarations of a style attribute.
func ParseInline(s string) []Decl {
	if len(s) > MaxSheetBytes {
		s = s[:MaxSheetBytes]
	}
	return parseDecls(Tokenize(s))
}

type parser struct {
	toks []Token
	i    int
}

func (p *parser) peek() Token { return p.toks[p.i] }

func (p *parser) next() Token {
	t := p.toks[p.i]
	if t.Kind != EOF {
		p.i++
	}
	return t
}

// component consumes one component value and appends its tokens, nested
// blocks and functions included, to out (§5.4.7).
func (p *parser) component(out []Token) []Token {
	t := p.next()
	out = append(out, t)
	var end Kind
	switch t.Kind {
	case LBrace:
		end = RBrace
	case LBracket:
		end = RBracket
	case LParen, Function:
		end = RParen
	default:
		return out
	}
	for {
		switch k := p.peek().Kind; k {
		case EOF:
			return out
		case end:
			return append(out, p.next())
		}
		out = p.component(out)
	}
}

// block consumes a {} block whose '{' was just read, returning its
// contents without the braces.
func (p *parser) block() []Token {
	var out []Token
	for {
		switch p.peek().Kind {
		case EOF:
			return append(out, Token{Kind: EOF})
		case RBrace:
			p.next()
			return append(out, Token{Kind: EOF})
		}
		out = p.component(out)
	}
}

// rules consumes a list of rules (§5.4.1) into sh, under media.
func (p *parser) rules(sh *Sheet, media []MediaList, top bool) {
	for len(sh.Rules) < MaxRules {
		switch t := p.peek(); t.Kind {
		case EOF:
			return
		case Whitespace:
			p.next()
		case CDO, CDC:
			p.next()
			if !top {
				p.qualified(sh, media)
			}
		case AtKeyword:
			p.next()
			p.atRule(sh, media, strings.ToLower(t.Value))
		default:
			p.qualified(sh, media)
		}
	}
}

func (p *parser) atRule(sh *Sheet, media []MediaList, name string) {
	var prelude []Token
	for {
		switch p.peek().Kind {
		case Semicolon:
			p.next()
			return // @import, @charset, @namespace: nothing glass does
		case EOF:
			return
		case LBrace:
			p.next()
			body := p.block()
			if name == "media" {
				inner := &parser{toks: body}
				m := append(append([]MediaList(nil), media...), parseMedia(prelude))
				inner.rules(sh, m, false)
			}
			// @font-face, @keyframes, @supports, @page...: skipped whole.
			return
		}
		prelude = p.component(prelude)
	}
}

func (p *parser) qualified(sh *Sheet, media []MediaList) {
	var prelude []Token
	for {
		switch p.peek().Kind {
		case EOF:
			return // a rule with no block is dropped
		case LBrace:
			p.next()
			body := p.block()
			sels, ok := parseSelectors(prelude)
			if !ok {
				return
			}
			if decls := parseDecls(body); len(decls) > 0 {
				sh.Rules = append(sh.Rules, Rule{Selectors: sels, Decls: decls, Media: media})
			}
			return
		}
		prelude = p.component(prelude)
	}
}

// parseDecls parses a declaration list (§5.4.5); toks may or may not end
// with EOF.
func parseDecls(toks []Token) []Decl {
	if len(toks) == 0 || toks[len(toks)-1].Kind != EOF {
		toks = append(toks, Token{Kind: EOF})
	}
	p := &parser{toks: toks}
	var out []Decl
	for {
		switch t := p.peek(); t.Kind {
		case EOF:
			return out
		case Whitespace, Semicolon:
			p.next()
		case Ident:
			var d []Token
			for k := p.peek().Kind; k != Semicolon && k != EOF; k = p.peek().Kind {
				d = p.component(d)
			}
			if decl, ok := makeDecl(d); ok {
				out = append(out, decl)
			}
		default:
			// Not a declaration (a nested rule, junk): skip to the next ';'.
			for k := p.peek().Kind; k != Semicolon && k != EOF; k = p.peek().Kind {
				p.component(nil)
			}
		}
	}
}

func makeDecl(d []Token) (Decl, bool) {
	name := strings.ToLower(d[0].Value)
	i := 1
	for i < len(d) && d[i].Kind == Whitespace {
		i++
	}
	if i >= len(d) || d[i].Kind != Colon {
		return Decl{}, false
	}
	v := trimWS(d[i+1:])
	imp := false
	if n := len(v); n >= 2 && v[n-1].Kind == Ident && strings.EqualFold(v[n-1].Value, "important") {
		j := n - 2
		for j >= 0 && v[j].Kind == Whitespace {
			j--
		}
		if j >= 0 && v[j].Kind == Delim && v[j].Value == "!" {
			imp, v = true, trimWS(v[:j])
		}
	}
	if len(v) == 0 || strings.HasPrefix(name, "--") {
		return Decl{}, false // custom properties need var(), which glass lacks
	}
	d2 := Decl{Name: name, Value: v, Important: imp}
	d2.long = longhandsOf(d2)
	if d2.long == nil {
		return Decl{}, false // unknown, or invalid: dropped now, so an earlier one stands
	}
	return d2, true
}

func trimWS(t []Token) []Token {
	for len(t) > 0 && t[0].Kind == Whitespace {
		t = t[1:]
	}
	for len(t) > 0 && t[len(t)-1].Kind == Whitespace {
		t = t[:len(t)-1]
	}
	return t
}

// splitCommas splits a component list at its top-level commas.
func splitCommas(t []Token) [][]Token {
	var out [][]Token
	depth, start := 0, 0
	for i, x := range t {
		switch x.Kind {
		case LParen, Function, LBracket, LBrace:
			depth++
		case RParen, RBracket, RBrace:
			depth--
		case Comma:
			if depth == 0 {
				out = append(out, t[start:i])
				start = i + 1
			}
		}
	}
	return append(out, t[start:])
}

// Media is what @media conditions are evaluated against.
type Media struct {
	Width, Height float64 // viewport, CSS px
	Dark          bool    // prefers-color-scheme: dark
}

// MediaList is one @media prelude: true if any query in it holds.
type MediaList []mediaQuery

type mediaQuery struct {
	not   bool
	never bool // an unknown media type or feature
	feats []mediaFeature
}

type mediaFeature struct {
	name string // min-width, max-width, width, ... or prefers-color-scheme
	px   float64
	kw   string
}

// Match reports whether the list holds in m.
func (l MediaList) Match(m Media) bool {
	if len(l) == 0 {
		return true
	}
	for _, q := range l {
		if q.match(m) {
			return true
		}
	}
	return false
}

func (q mediaQuery) match(m Media) bool {
	ok := !q.never
	for _, f := range q.feats {
		if !ok {
			break
		}
		switch f.name {
		case "min-width":
			ok = m.Width >= f.px
		case "max-width":
			ok = m.Width <= f.px
		case "width":
			ok = m.Width == f.px
		case "min-height":
			ok = m.Height >= f.px
		case "max-height":
			ok = m.Height <= f.px
		case "prefers-color-scheme":
			ok = (f.kw == "dark") == m.Dark
		case "orientation":
			ok = (f.kw == "landscape") == (m.Width >= m.Height)
		default:
			ok = false
		}
	}
	return ok != q.not
}

func parseMedia(prelude []Token) MediaList {
	var l MediaList
	for _, part := range splitCommas(prelude) {
		part = trimWS(part)
		var q mediaQuery
		if len(part) == 0 {
			q.never = true
		}
		for i := 0; i < len(part); i++ {
			t := part[i]
			switch t.Kind {
			case Whitespace:
			case Ident:
				switch strings.ToLower(t.Value) {
				case "not":
					q.not = true
				case "only", "and", "all", "screen":
				default: // print, speech, or a typo
					q.never = true
				}
			case LParen:
				j := i + 1
				for j < len(part) && part[j].Kind != RParen {
					j++
				}
				f, ok := parseFeature(trimWS(part[i+1 : min(j, len(part))]))
				if !ok {
					q.never = true
				}
				q.feats = append(q.feats, f)
				i = j
			default:
				q.never = true
			}
		}
		l = append(l, q)
	}
	return l
}

func parseFeature(t []Token) (mediaFeature, bool) {
	if len(t) == 0 || t[0].Kind != Ident {
		return mediaFeature{}, false
	}
	f := mediaFeature{name: strings.ToLower(t[0].Value)}
	rest := trimWS(t[1:])
	if len(rest) == 0 || rest[0].Kind != Colon {
		return f, false
	}
	v := trimWS(rest[1:])
	if len(v) != 1 {
		return f, false
	}
	switch v[0].Kind {
	case Ident:
		f.kw = strings.ToLower(v[0].Value)
		return f, true
	case Dimension, Number:
		px, ok := absLength(v[0], 16)
		f.px = px
		return f, ok
	}
	return f, false
}
