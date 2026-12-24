package md

import (
	"bufio"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type renderer struct {
	w        *bufio.Writer
	opt      Options
	last     byte // last byte written; '\n' at the start, like the reference renderer
	noTags   int  // inside image alt text: text only
	in       inlineParser
	err      error
	topLevel bool
}

func (r *renderer) lit(s string) {
	if s == "" || r.err != nil {
		return
	}
	_, r.err = r.w.WriteString(s)
	r.last = s[len(s)-1]
}

func (r *renderer) cr() {
	if r.last != '\n' {
		r.lit("\n")
	}
}

func (r *renderer) out(s string) { r.lit(escapeHTML(s)) }

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func escapeHTML(s string) string {
	if strings.ContainsAny(s, `&<>"`) {
		return htmlEscaper.Replace(s)
	}
	return s
}

// open writes <tag> with data-line when the option is on.
func (r *renderer) open(tag string, n *node, attrs ...string) {
	if r.noTags > 0 {
		return
	}
	r.lit("<")
	r.lit(tag)
	for i := 0; i+1 < len(attrs); i += 2 {
		r.lit(" ")
		r.lit(attrs[i])
		r.lit(`="`)
		r.out(attrs[i+1])
		r.lit(`"`)
	}
	if r.opt.Lines && n != nil && n.line > 0 {
		r.lit(` data-line="`)
		r.lit(strconv.Itoa(n.line))
		r.lit(`"`)
	}
	r.lit(">")
}

func (r *renderer) close(tag string) {
	if r.noTags == 0 {
		r.lit("</")
		r.lit(tag)
		r.lit(">")
	}
}

func (r *renderer) top(n *node) { r.block(n) }

func (r *renderer) block(n *node) {
	switch n.kind {
	case kPara:
		if gp := n.parent; gp != nil && gp.kind == kItem && gp.parent != nil && gp.parent.list.tight {
			r.checkbox(n)
			r.inlines(n, string(n.content))
			return
		}
		r.cr()
		r.open("p", n)
		r.checkbox(n)
		r.inlines(n, string(n.content))
		r.close("p")
		r.cr()
	case kHeading:
		t := "h" + strconv.Itoa(n.level)
		r.cr()
		r.open(t, n)
		r.inlines(n, string(n.content))
		r.close(t)
		r.cr()
	case kCode:
		r.cr()
		r.open("pre", n)
		lang := ""
		if f := strings.Fields(n.info); len(f) > 0 {
			lang = f[0]
			r.open("code", nil, "class", "language-"+lang)
		} else {
			r.open("code", nil)
		}
		if h, ok := r.highlight(lang, n.literal); ok {
			r.lit(h)
		} else {
			r.out(n.literal)
		}
		r.close("code")
		r.close("pre")
		r.cr()
	case kHR:
		r.cr()
		r.lit("<hr")
		if r.opt.Lines {
			r.lit(` data-line="` + strconv.Itoa(n.line) + `"`)
		}
		r.lit(" />")
		r.cr()
	case kQuote:
		r.cr()
		r.open("blockquote", n)
		r.cr()
		r.children(n)
		r.cr()
		r.close("blockquote")
		r.cr()
	case kList:
		t := "ul"
		var attrs []string
		if n.list.ordered {
			t = "ol"
			if n.list.start != 1 {
				attrs = []string{"start", strconv.Itoa(n.list.start)}
			}
		}
		r.cr()
		r.open(t, n, attrs...)
		r.cr()
		r.children(n)
		r.cr()
		r.close(t)
		r.cr()
	case kItem:
		r.open("li", n)
		r.taskBox(n)
		r.children(n)
		r.close("li")
		r.cr()
	case kHTML:
		r.cr()
		if r.opt.Safe {
			r.lit("<!-- raw HTML omitted -->")
		} else {
			r.lit(n.literal)
		}
		r.cr()
	case kTable:
		r.table(n)
	}
}

func (r *renderer) highlight(lang, code string) (string, bool) {
	if r.opt.Highlight == nil || lang == "" || r.noTags > 0 {
		return "", false
	}
	return r.opt.Highlight(lang, code)
}

func (r *renderer) children(n *node) {
	for c := n.first; c != nil; c = c.next {
		r.block(c)
	}
}

// taskBox marks a GFM task list item: its paragraph starts with "[ ]" or
// "[x]" and whitespace, then text. The box is drawn inside the paragraph.
func (r *renderer) taskBox(item *node) {
	p := item.first
	if p == nil || p.kind != kPara {
		return
	}
	c := p.content
	if len(c) < 5 || c[0] != '[' || c[2] != ']' || (c[3] != ' ' && c[3] != '\t') {
		return
	}
	if (c[1] != ' ' && c[1] != 'x' && c[1] != 'X') || isBlank(c[4:]) {
		return
	}
	p.task = c[1] | 0x20 // ' ' stays ' ', 'X' becomes 'x'
	p.content = c[3:]
}

func (r *renderer) checkbox(p *node) {
	switch p.task {
	case ' ':
		r.lit(`<input disabled="" type="checkbox"> `)
	case 'x':
		r.lit(`<input checked="" disabled="" type="checkbox"> `)
	}
}

// inlines parses s into n's children, renders them and drops them.
func (r *renderer) inlines(n *node, s string) {
	n.first, n.last = nil, nil
	r.in.parse(n, s)
	r.inline(n)
	n.first, n.last, n.content = nil, nil, nil
}

func (r *renderer) inline(n *node) {
	for c := n.first; c != nil; c = c.next {
		switch c.kind {
		case kText:
			r.out(c.literal)
		case kSoft:
			r.lit("\n")
		case kHard:
			if r.noTags == 0 {
				r.lit("<br />")
			}
			r.lit("\n")
		case kCodeSpan:
			r.open("code", nil)
			r.out(c.literal)
			r.close("code")
		case kEmph, kStrong, kDel:
			t := "em"
			if c.kind == kStrong {
				t = "strong"
			} else if c.kind == kDel {
				t = "del"
			}
			r.open(t, nil)
			r.inline(c)
			r.close(t)
		case kLink:
			attrs := []string{"href", r.url(c.dest, false)}
			if c.title != "" {
				attrs = append(attrs, "title", c.title)
			}
			r.open("a", nil, attrs...)
			r.inline(c)
			r.close("a")
		case kImage:
			if r.noTags == 0 {
				r.lit(`<img src="` + escapeHTML(r.url(c.dest, true)) + `" alt="`)
			}
			r.noTags++
			r.inline(c)
			r.noTags--
			if r.noTags == 0 {
				if c.title != "" {
					r.lit(`" title="` + escapeHTML(c.title))
				}
				r.lit(`" />`)
			}
		case kRawHTML:
			if r.opt.Safe {
				r.lit("<!-- raw HTML omitted -->")
			} else {
				r.lit(c.literal)
			}
		}
	}
}

var (
	reUnsafeURL = regexp.MustCompile(`(?i)^(?:javascript|vbscript|file|data):`)
	reSafeData  = regexp.MustCompile(`(?i)^data:image/(?:png|gif|jpeg|webp)`)
)

// url drops script-capable schemes in Safe mode; data: images stay.
func (r *renderer) url(u string, image bool) string {
	if r.opt.Safe && reUnsafeURL.MatchString(u) && !(image && reSafeData.MatchString(u)) {
		return ""
	}
	return u
}

var reEscOrEntity = regexp.MustCompile("\\\\[" + regexp.QuoteMeta(escapable) + "]|&(?:#[xX][0-9a-fA-F]{1,6}|#[0-9]{1,7}|[A-Za-z][A-Za-z0-9]{1,31});")

// unescapeString resolves backslash escapes and entities (link
// destinations, titles, info strings).
func unescapeString(s string) string {
	if !strings.ContainsAny(s, `\&`) {
		return s
	}
	return reEscOrEntity.ReplaceAllStringFunc(s, func(m string) string {
		if m[0] == '\\' {
			return m[1:]
		}
		return decodeEntity(m)
	})
}

// decodeEntity decodes one &…; reference, or returns it unchanged when the
// name is unknown. Numeric references follow CommonMark, not HTML's
// windows-1252 quirks.
func decodeEntity(m string) string {
	if len(m) > 2 && m[1] == '#' {
		var v uint64
		var err error
		if m[2] == 'x' || m[2] == 'X' {
			v, err = strconv.ParseUint(m[3:len(m)-1], 16, 32)
		} else {
			v, err = strconv.ParseUint(m[2:len(m)-1], 10, 32)
		}
		if err != nil || v == 0 || v > utf8.MaxRune || (v >= 0xD800 && v <= 0xDFFF) {
			return "\uFFFD"
		}
		return string(rune(v))
	}
	// html.UnescapeString leaves an unknown name alone, and decodes a legacy
	// prefix of one ("&copyx;" → "©x;"). Either way a ';' survives, while a
	// real &name; never decodes to one (except &semi;).
	if m == "&semi;" {
		return ";"
	}
	if d := html.UnescapeString(m); !strings.HasSuffix(d, ";") {
		return d
	}
	return m
}

const hexDigits = "0123456789ABCDEF"

// normalizeURI percent-encodes what may not appear in a URL, keeping valid
// %XX escapes and the reserved characters, like the reference mdurl.encode.
func normalizeURI(u string) string {
	var b strings.Builder
	for i := 0; i < len(u); i++ {
		c := u[i]
		switch {
		case c == '%' && i+2 < len(u) && isHex(u[i+1]) && isHex(u[i+2]):
			b.WriteString(u[i : i+3])
			i += 2
		case c < 0x80 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte(";/?:@&=+$,-_.!~*'()#", c) >= 0):
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&15])
		}
	}
	return b.String()
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
