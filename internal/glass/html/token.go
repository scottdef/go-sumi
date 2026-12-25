package html

import (
	"bufio"
	stdhtml "html"
	"io"
	"strings"
	"unicode/utf8"
)

type tokenKind uint8

const (
	tEOF tokenKind = iota
	tText
	tStart
	tEnd
	tComment
	tDoctype
)

type token struct {
	kind        tokenKind
	data        string // text, comment, doctype name, or tag name
	attr        []Attr
	selfClosing bool
}

// tokenizer reads tokens one at a time, so a parse holds the tree but
// never the whole input.
type tokenizer struct {
	r       *bufio.Reader
	n, max  int64 // bytes read, and the limit
	over    bool  // the input went past max
	err     error // a read error other than EOF
	rawTag  string
	rawKind rawKind
	b       strings.Builder

	// One byte of pushback. bufio's UnreadByte can't be used: any Peek
	// between the read and the unread makes it fail.
	last byte
	pb   bool
}

type rawKind uint8

const (
	notRaw    rawKind = iota
	rawText           // script, style, xmp, iframe, noembed, noframes
	rcdata            // title, textarea: entities decoded
	plaintext         // everything to the end
)

func newTokenizer(r io.Reader, max int64) *tokenizer {
	return &tokenizer{r: bufio.NewReaderSize(r, 4096), max: max}
}

// readByte returns the next input byte, normalizing CR and CRLF to LF as
// the spec's preprocessing does. ok is false at the end or the limit.
func (z *tokenizer) readByte() (byte, bool) {
	if z.pb {
		z.pb = false
		z.n++
		return z.last, true
	}
	if z.n >= z.max {
		if _, err := z.r.Peek(1); err == nil {
			z.over = true
		}
		return 0, false
	}
	c, err := z.r.ReadByte()
	if err != nil {
		if err != io.EOF {
			z.err = err
		}
		return 0, false
	}
	z.n++
	if c == '\r' {
		if p, err := z.r.Peek(1); err == nil && p[0] == '\n' {
			z.r.ReadByte()
			z.n++
		}
		c = '\n'
	}
	z.last = c
	return c, true
}

// unread pushes back the byte readByte last returned.
func (z *tokenizer) unread() {
	z.pb = true
	z.n--
}

// peek returns the next n bytes without consuming them, pushback first.
func (z *tokenizer) peek(n int) ([]byte, error) {
	if !z.pb {
		return z.r.Peek(n)
	}
	p, err := z.r.Peek(n - 1)
	return append([]byte{z.last}, p...), err
}

// peekFold reports whether the input continues with s, ASCII case folded.
func (z *tokenizer) peekFold(s string) bool {
	p, err := z.peek(len(s))
	if err != nil {
		return false
	}
	return strings.EqualFold(string(p), s)
}

func (z *tokenizer) skip(n int) {
	for i := 0; i < n; i++ {
		z.readByte()
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func isAlpha(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// clean makes s valid UTF-8 with no NULs, the two things later stages
// would otherwise have to check everywhere.
func clean(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	}
	return s
}

func unescape(s string) string {
	if strings.IndexByte(s, '&') >= 0 {
		s = stdhtml.UnescapeString(s)
	}
	return clean(s)
}

// setRaw switches the tokenizer into a raw-text state after a start tag.
func (z *tokenizer) setRaw(tag string, k rawKind) { z.rawTag, z.rawKind = tag, k }

func (z *tokenizer) next() token {
	switch z.rawKind {
	case rawText, rcdata:
		return z.raw()
	case plaintext:
		z.b.Reset()
		for {
			c, ok := z.readByte()
			if !ok {
				break
			}
			z.b.WriteByte(c)
		}
		z.rawKind = notRaw
		if z.b.Len() == 0 {
			return token{kind: tEOF}
		}
		return token{kind: tText, data: clean(z.b.String())}
	}
	c, ok := z.readByte()
	if !ok {
		return token{kind: tEOF}
	}
	if c == '<' {
		if t, ok := z.markup(); ok {
			return t
		}
		// A '<' that starts no tag is text.
	}
	z.b.Reset()
	z.b.WriteByte(c)
	for {
		c, ok := z.readByte()
		if !ok {
			break
		}
		if c == '<' {
			if p, err := z.peek(1); err == nil && (isAlpha(p[0]) || p[0] == '/' || p[0] == '!' || p[0] == '?') {
				z.unread()
				break
			}
		}
		z.b.WriteByte(c)
	}
	return token{kind: tText, data: unescape(z.b.String())}
}

// markup reads what follows a '<'. ok is false if it starts no markup, and
// then the '<' is text and nothing more was consumed.
func (z *tokenizer) markup() (token, bool) {
	p, err := z.peek(1)
	if err != nil {
		return token{}, false
	}
	switch c := p[0]; {
	case c == '!':
		z.readByte()
		if z.peekFold("--") {
			z.skip(2)
			return z.comment(), true
		}
		if z.peekFold("doctype") {
			z.skip(7)
			return z.doctype(), true
		}
		return z.bogusComment(), true
	case c == '?':
		return z.bogusComment(), true
	case c == '/':
		z.readByte()
		q, err := z.peek(1)
		if err != nil {
			z.unread()
			return token{}, false
		}
		if q[0] == '>' { // "</>" is dropped
			z.readByte()
			return token{kind: tComment, data: ""}, true
		}
		if !isAlpha(q[0]) {
			return z.bogusComment(), true
		}
		t := z.tag()
		t.kind = tEnd
		t.attr, t.selfClosing = nil, false
		return t, true
	case isAlpha(c):
		t := z.tag()
		t.kind = tStart
		return t, true
	}
	return token{}, false
}

func (z *tokenizer) comment() token {
	z.b.Reset()
	// "<!-->" and "<!--->" are empty comments.
	if z.peekFold(">") {
		z.readByte()
		return token{kind: tComment}
	}
	if z.peekFold("->") {
		z.skip(2)
		return token{kind: tComment}
	}
	for {
		c, ok := z.readByte()
		if !ok {
			break
		}
		if c == '-' && z.peekFold("->") {
			z.skip(2)
			break
		}
		if c == '-' && z.peekFold("-!>") {
			z.skip(3)
			break
		}
		z.b.WriteByte(c)
	}
	return token{kind: tComment, data: clean(z.b.String())}
}

func (z *tokenizer) bogusComment() token {
	z.b.Reset()
	for {
		c, ok := z.readByte()
		if !ok || c == '>' {
			break
		}
		z.b.WriteByte(c)
	}
	return token{kind: tComment, data: clean(z.b.String())}
}

func (z *tokenizer) doctype() token {
	z.b.Reset()
	for {
		c, ok := z.readByte()
		if !ok || c == '>' {
			break
		}
		z.b.WriteByte(c)
	}
	f := strings.Fields(z.b.String())
	name := ""
	if len(f) > 0 {
		name = strings.ToLower(clean(f[0]))
	}
	return token{kind: tDoctype, data: name}
}

// tag reads a tag name and its attributes, up to and including '>'.
func (z *tokenizer) tag() token {
	var t token
	z.b.Reset()
	for {
		c, ok := z.readByte()
		if !ok {
			t.data = clean(z.b.String())
			return t
		}
		if isSpace(c) || c == '/' || c == '>' {
			z.unread()
			break
		}
		z.b.WriteByte(lower(c))
	}
	t.data = clean(z.b.String())
	for {
		c, ok := z.readByte()
		if !ok {
			return t
		}
		switch {
		case isSpace(c):
			continue
		case c == '>':
			return t
		case c == '/':
			if p, err := z.peek(1); err == nil && p[0] == '>' {
				z.readByte()
				t.selfClosing = true
				return t
			}
			continue
		}
		z.unread()
		k, v := z.attr()
		if k == "" {
			continue
		}
		dup := false
		for _, a := range t.attr {
			if a.Key == k {
				dup = true // the first one wins
				break
			}
		}
		if !dup {
			t.attr = append(t.attr, Attr{k, v})
		}
	}
}

func (z *tokenizer) attr() (key, val string) {
	z.b.Reset()
	first := true
	for {
		c, ok := z.readByte()
		if !ok {
			return clean(z.b.String()), ""
		}
		// A leading '=' is part of the name; otherwise these end it.
		if isSpace(c) || c == '/' || c == '>' || (c == '=' && !first) {
			z.unread()
			break
		}
		first = false
		z.b.WriteByte(lower(c))
	}
	key = clean(z.b.String())
	for {
		c, ok := z.readByte()
		if !ok {
			return key, ""
		}
		if isSpace(c) {
			continue
		}
		if c != '=' {
			z.unread()
			return key, ""
		}
		break
	}
	for {
		c, ok := z.readByte()
		if !ok {
			return key, ""
		}
		if isSpace(c) {
			continue
		}
		z.b.Reset()
		if c == '"' || c == '\'' {
			for {
				d, ok := z.readByte()
				if !ok || d == c {
					break
				}
				z.b.WriteByte(d)
			}
			return key, unescape(z.b.String())
		}
		if c == '>' {
			z.unread()
			return key, ""
		}
		z.b.WriteByte(c)
		for {
			d, ok := z.readByte()
			if !ok {
				break
			}
			if isSpace(d) || d == '>' {
				z.unread()
				break
			}
			z.b.WriteByte(d)
		}
		return key, unescape(z.b.String())
	}
}

// raw reads the contents of a raw-text or RCDATA element up to its end tag,
// which it leaves for the next call.
func (z *tokenizer) raw() token {
	z.b.Reset()
	tag := z.rawTag
	for {
		c, ok := z.readByte()
		if !ok {
			break
		}
		if c == '<' && z.peekFold("/"+tag) {
			p, err := z.peek(len(tag) + 2)
			end := err != nil // at EOF right after the name
			if err == nil {
				d := p[len(tag)+1]
				end = isSpace(d) || d == '/' || d == '>'
			}
			if end {
				z.unread()
				break
			}
		}
		z.b.WriteByte(c)
	}
	kind := z.rawKind
	z.rawKind, z.rawTag = notRaw, ""
	if z.b.Len() == 0 {
		return z.next()
	}
	s := z.b.String()
	if kind == rcdata {
		s = unescape(s)
	} else {
		s = clean(s)
	}
	return token{kind: tText, data: s}
}
