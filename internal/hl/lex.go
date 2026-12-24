package hl

import (
	"bytes"
	"strings"
)

// spec describes one language for the table-driven lexer.
type spec struct {
	keywords  map[string]bool
	line      []string    // line comment openers
	block     [][2]string // block comment open, close
	quotes    string      // string delimiters
	multiline string      // the quotes whose strings may span lines
	triple    bool        // Python's ''' and """
	noEscape  string      // quotes inside which backslash is literal (sh ')
	wordHash  bool        // '#' opens a comment only at the start of a word (sh)
	directive bool        // '#' at the start of a line opens a k directive (C)
	at        bool        // @rules are keywords (CSS)
	identX    string      // bytes besides [A-Za-z0-9_] allowed inside identifiers
	html      bool        // tag mode: tag names k, quoted values s, only inside tags
}

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var specs = map[string]*spec{
	"js": {
		keywords: words(`async await break case catch class const continue debugger default delete do else export
			extends false finally for from function if import in instanceof let new null of return static super switch
			this throw true try typeof undefined var void while with yield`),
		line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: "\"'`", multiline: "`", identX: "$",
	},
	"css": {
		keywords: words(`!important inherit initial unset revert none auto`),
		block:    [][2]string{{"/*", "*/"}}, quotes: `"'`, at: true, identX: "-",
	},
	"html": {block: [][2]string{{"<!--", "-->"}}, quotes: `"'`, multiline: `"'`, html: true, identX: "-:"},
	"json": {keywords: words(`true false null`), quotes: `"`},
	"sh": {
		keywords: words(`if then else elif fi for while until do done case esac in function return local export
			readonly declare set unset shift exit break continue select time trap source alias`),
		line: []string{"#"}, quotes: "\"'`", multiline: "\"'`", noEscape: "'", wordHash: true,
	},
	"py": {
		keywords: words(`False None True and as assert async await break class continue def del elif else except
			finally for from global if import in is lambda nonlocal not or pass raise return try while with yield
			match case self`),
		line: []string{"#"}, quotes: `"'`, triple: true,
	},
	"c": {
		keywords: words(`auto break case char const continue default do double else enum extern float for goto if
			inline int long register restrict return short signed sizeof static struct switch typedef union unsigned
			void volatile while bool true false NULL`),
		line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: `"'`, directive: true,
	},
}

func isIdentStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }

func (s *spec) isIdent(c byte) bool {
	return isIdentStart(c) || isDigit(c) || strings.IndexByte(s.identX, c) >= 0
}

// lex highlights src with s. Every byte of src lands in the output exactly
// once, escaped, either plain or inside one span.
func lex(b *bytes.Buffer, s *spec, src []byte) {
	plain := 0 // start of the pending plain text
	flush := func(i int) { esc(b, src[plain:i]); plain = i }
	emit := func(class byte, i, j int) { flush(i); span(b, class, src[i:j]); plain = j }
	inTag := false
	lineStart := true
	for i := 0; i < len(src); {
		c := src[i]
		rest := src[i:]
		if c == '\n' {
			lineStart = true
			i++
			continue
		}
		atLine := lineStart
		if c != ' ' && c != '\t' {
			lineStart = false
		}
		if j := s.comment(src, i); j > i {
			emit('c', i, j)
			i = j
			continue
		}
		if s.html {
			switch {
			case !inTag && c == '<' && i+1 < len(src) && (isIdentStart(src[i+1]) || src[i+1] == '/' || src[i+1] == '!' || src[i+1] == '?'):
				j := i + 1
				for j < len(src) && (src[j] == '/' || src[j] == '!' || src[j] == '?') {
					j++
				}
				k := j
				for k < len(src) && s.isIdent(src[k]) {
					k++
				}
				flush(j)
				emit('k', j, k)
				i, inTag = k, true
				continue
			case inTag && c == '>':
				inTag = false
				i++
				continue
			case !inTag:
				i++ // text between tags: no strings, numbers or keywords
				continue
			}
		}
		if strings.IndexByte(s.quotes, c) >= 0 {
			j := s.str(src, i)
			emit('s', i, j)
			i = j
			continue
		}
		if s.directive && atLine && c == '#' {
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				j++
			}
			for j < len(src) && s.isIdent(src[j]) {
				j++
			}
			emit('k', i, j)
			i = j
			continue
		}
		prevIdent := i > 0 && s.isIdent(src[i-1])
		if !prevIdent && (isDigit(c) || c == '.' && i+1 < len(src) && isDigit(src[i+1])) {
			j := i + 1
			for j < len(src) && (s.isIdent(src[j]) || src[j] == '.' ||
				(src[j] == '-' || src[j] == '+') && (src[j-1] == 'e' || src[j-1] == 'E') && !strings.HasPrefix(string(src[i:j]), "0x")) {
				j++
			}
			emit('n', i, j)
			i = j
			continue
		}
		if !prevIdent && (isIdentStart(c) || (s.at && c == '@') || c == '!' && s.keywords["!important"] && bytes.HasPrefix(rest, []byte("!important"))) {
			j := i + 1
			for j < len(src) && s.isIdent(src[j]) {
				j++
			}
			if w := string(src[i:j]); s.keywords[w] || (s.at && c == '@' && j > i+1) {
				emit('k', i, j)
			}
			i = j
			continue
		}
		i++
	}
	flush(len(src))
}

// comment returns the end of a comment starting at i, or i.
func (s *spec) comment(src []byte, i int) int {
	rest := src[i:]
	for _, l := range s.line {
		if bytes.HasPrefix(rest, []byte(l)) {
			if s.wordHash && i > 0 && strings.IndexByte(" \t\n;|&(", src[i-1]) < 0 {
				continue
			}
			return lineEnd(src, i)
		}
	}
	for _, bl := range s.block {
		if bytes.HasPrefix(rest, []byte(bl[0])) {
			return closeAt(src, i+len(bl[0]), bl[1])
		}
	}
	return i
}

// str returns the end of the string literal opening at i.
func (s *spec) str(src []byte, i int) int {
	q := src[i]
	if s.triple && i+2 < len(src) && src[i+1] == q && src[i+2] == q {
		return closeAt(src, i+3, string([]byte{q, q, q}))
	}
	multi := strings.IndexByte(s.multiline, q) >= 0
	esc := strings.IndexByte(s.noEscape, q) < 0
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			if esc {
				j++
			}
		case q:
			return j + 1
		case '\n':
			if !multi {
				return j // unterminated: stop at the end of the line
			}
		}
	}
	return len(src)
}
