package css

import (
	"sort"
	"strings"
	"sync"

	"sumi/internal/glass/html"
)

// Env is what a cascade is computed for.
type Env struct {
	Media Media
}

// Styles holds every element's computed style.
type Styles struct {
	m map[*html.Node]*Style
}

// Of returns n's style; a text node gets its parent element's. A node
// outside the styled tree gets the initial style.
func (s *Styles) Of(n *html.Node) *Style {
	for ; n != nil; n = n.Parent {
		if st, ok := s.m[n]; ok {
			return st
		}
	}
	st := initial()
	return &st
}

// origin layers, lowest first (CSS Cascade 4 §6.2).
const (
	layerUA = iota
	layerHints
	layerAuthor
	layerAuthorImportant
	layerUAImportant
)

type entry struct {
	sel   *Selector
	decls []Decl
	ua    bool
	order int
}

type index struct {
	byID, byClass, byTag map[string][]*entry
	any                  []*entry
}

func (x *index) add(e *entry) {
	last := e.sel.parts[len(e.sel.parts)-1]
	switch {
	case len(last.ids) > 0:
		x.byID[last.ids[0]] = append(x.byID[last.ids[0]], e)
	case len(last.classes) > 0:
		x.byClass[last.classes[0]] = append(x.byClass[last.classes[0]], e)
	case last.tag != "" && last.tag != "*":
		x.byTag[last.tag] = append(x.byTag[last.tag], e)
	default:
		x.any = append(x.any, e)
	}
}

var (
	uaOnce  sync.Once
	uaRules *Sheet
)

func uaSheet() *Sheet {
	uaOnce.Do(func() { uaRules = ParseSheet(uaCSS) })
	return uaRules
}

// Compute runs the cascade over doc with the UA sheet, then sheets in
// order (as DocumentSheets returns them), then style attributes.
func Compute(doc *html.Node, sheets []*Sheet, env Env) *Styles {
	x := &index{byID: map[string][]*entry{}, byClass: map[string][]*entry{}, byTag: map[string][]*entry{}}
	order := 0
	addSheet := func(sh *Sheet, ua bool) {
		if !sh.Media.Match(env.Media) {
			return
		}
		for ri := range sh.Rules {
			r := &sh.Rules[ri]
			ok := true
			for _, m := range r.Media {
				ok = ok && m.Match(env.Media)
			}
			if !ok {
				continue
			}
			for si := range r.Selectors {
				x.add(&entry{sel: &r.Selectors[si], decls: r.Decls, ua: ua, order: order})
				order++
			}
		}
	}
	addSheet(uaSheet(), true)
	for _, sh := range sheets {
		addSheet(sh, false)
	}
	c := &cascader{x: x, env: env, out: &Styles{m: map[*html.Node]*Style{}}, root: 16}
	for n := doc.FirstChild; n != nil; n = n.Next {
		c.walk(n, nil)
	}
	return c.out
}

type cascader struct {
	x    *index
	env  Env
	out  *Styles
	root float64 // the root element's font size, for rem

	cand  []*entry
	found []found
	decl  [numProps][]Token
}

type found struct {
	d     *Decl
	layer int
	spec  uint32
	order int
}

func (c *cascader) walk(n *html.Node, parent *Style) {
	if n.Type != html.Element {
		return
	}
	st := c.style(n, parent)
	if parent == nil {
		c.root = st.FontSize
	}
	c.out.m[n] = st
	for ch := n.FirstChild; ch != nil; ch = ch.Next {
		c.walk(ch, st)
	}
}

func (c *cascader) style(n *html.Node, parent *Style) *Style {
	c.cand = c.cand[:0]
	if id, ok := n.Get("id"); ok {
		c.cand = append(c.cand, c.x.byID[id]...)
	}
	if cls, ok := n.Get("class"); ok {
		f := strings.Fields(cls)
		for i, k := range f {
			dup := false
			for _, j := range f[:i] {
				dup = dup || j == k
			}
			if !dup { // each entry sits in one bucket, so no rule is seen twice
				c.cand = append(c.cand, c.x.byClass[k]...)
			}
		}
	}
	c.cand = append(c.cand, c.x.byTag[n.Tag]...)
	c.cand = append(c.cand, c.x.any...)

	c.found = c.found[:0]
	for _, e := range c.cand {
		if !e.sel.Match(n) {
			continue
		}
		for i := range e.decls {
			d := &e.decls[i]
			layer := layerAuthor
			switch {
			case e.ua && d.Important:
				layer = layerUAImportant
			case e.ua:
				layer = layerUA
			case d.Important:
				layer = layerAuthorImportant
			}
			c.found = append(c.found, found{d, layer, e.sel.Specificity, e.order})
		}
	}
	for i, d := range hints(n) {
		d := d
		if d.long = longhandsOf(d); d.long != nil {
			c.found = append(c.found, found{&d, layerHints, 0, i})
		}
	}
	if s, ok := n.Get("style"); ok {
		for i, d := range ParseInline(s) {
			d := d
			layer := layerAuthor
			if d.Important {
				layer = layerAuthorImportant
			}
			// A style attribute beats any selector.
			c.found = append(c.found, found{&d, layer, 1 << 24, i})
		}
	}
	sort.SliceStable(c.found, func(i, j int) bool {
		a, b := c.found[i], c.found[j]
		if a.layer != b.layer {
			return a.layer < b.layer
		}
		if a.spec != b.spec {
			return a.spec < b.spec
		}
		return a.order < b.order
	})
	c.decl = [numProps][]Token{}
	for _, f := range c.found {
		for _, l := range f.d.long {
			c.decl[l.p] = l.v
		}
	}
	st := computeStyle(&c.decl, parent, c.root, c.env.Media)
	return &st
}

// hints are HTML's presentational attributes, which count as author
// declarations of specificity zero (HTML §15.3): GFM tables align their
// cells with align=, and old pages still use the rest.
func hints(n *html.Node) []Decl {
	var out []Decl
	add := func(name, value string) {
		v := trimWS(Tokenize(value))
		if len(v) > 0 && v[len(v)-1].Kind == EOF {
			v = trimWS(v[:len(v)-1])
		}
		if len(v) > 0 {
			out = append(out, Decl{Name: name, Value: v})
		}
	}
	dim := func(v string) string {
		v = strings.TrimSpace(v)
		if strings.HasSuffix(v, "%") {
			return v
		}
		if v != "" && strings.Trim(v, "0123456789.") == "" {
			return v + "px"
		}
		return ""
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "align":
			if n.Is("td", "th", "tr", "thead", "tbody", "tfoot", "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "caption") {
				switch v := strings.ToLower(a.Val); v {
				case "left", "right", "center", "justify":
					add("text-align", v)
				}
			}
		case "bgcolor":
			add("background-color", a.Val)
		case "color":
			if n.Is("font") {
				add("color", a.Val)
			}
		case "width":
			if n.Is("img", "table", "td", "th", "hr", "col") {
				add("width", dim(a.Val))
			}
		case "height":
			if n.Is("img", "td", "th", "tr") {
				add("height", dim(a.Val))
			}
		case "border":
			if n.Is("table", "img") {
				if w := dim(a.Val); w != "" {
					add("border", w+" outset")
				}
			}
		case "cellpadding":
			// applied to the cells below
		case "nowrap":
			if n.Is("td", "th") {
				add("white-space", "nowrap")
			}
		}
	}
	// A table's border and cellpadding reach its cells.
	if n.Is("td", "th") {
		for t := n.Parent; t != nil; t = t.Parent {
			if t.Is("table") {
				if b, ok := t.Get("border"); ok && dim(b) != "" && dim(b) != "0px" {
					add("border", "1px inset")
				}
				if p, ok := t.Get("cellpadding"); ok && dim(p) != "" {
					add("padding", dim(p))
				}
				break
			}
		}
	}
	return out
}

// DocumentSheets collects doc's stylesheets in tree order: <style>
// elements, and <link rel=stylesheet> through load, which returns false
// for a sheet it can't or won't fetch.
func DocumentSheets(doc *html.Node, load func(href string) (string, bool)) []*Sheet {
	var out []*Sheet
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Is("style"):
			sh := ParseSheet(n.TextContent())
			sh.Media = mediaAttr(n)
			out = append(out, sh)
		case n.Is("link"):
			rel, _ := n.Get("rel")
			href, ok := n.Get("href")
			if ok && load != nil && hasWord(rel, "stylesheet") && !hasWord(rel, "alternate") {
				if text, ok := load(href); ok {
					sh := ParseSheet(text)
					sh.Media = mediaAttr(n)
					out = append(out, sh)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.Next {
			walk(c)
		}
	}
	walk(doc)
	return out
}

func mediaAttr(n *html.Node) MediaList {
	if m, ok := n.Get("media"); ok && strings.TrimSpace(m) != "" {
		t := Tokenize(m)
		return parseMedia(t[:len(t)-1])
	}
	return nil
}

func hasWord(s, w string) bool {
	for _, f := range strings.Fields(strings.ToLower(s)) {
		if f == w {
			return true
		}
	}
	return false
}
