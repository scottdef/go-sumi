// Package css parses stylesheets and computes each element's style for
// glass: the CSS Syntax 3 tokenizer, rules and declarations, selectors
// with specificity, the cascade with inheritance, and typed computed values
// for the properties glass lays out and paints. Anything else is ignored,
// as a browser ignores what it doesn't know.
package css

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Kind is a token's type, after CSS Syntax 3 §4.
type Kind uint8

const (
	EOF Kind = iota
	Ident
	Function // Value is the name; the '(' is consumed
	AtKeyword
	Hash // Value without '#'; ID reports whether it is a valid identifier
	String
	BadString
	URL
	BadURL
	Delim
	Number
	Percentage
	Dimension // Num and Unit
	Whitespace
	CDO
	CDC
	Colon
	Semicolon
	Comma
	LBracket
	RBracket
	LParen
	RParen
	LBrace
	RBrace
)

// Token is one CSS token.
type Token struct {
	Kind  Kind
	Value string  // ident, function, at-keyword, hash, string, url text, or the delim
	Num   float64 // number, percentage, dimension
	Int   bool    // the number was written as an integer
	Unit  string  // dimension unit, lower case
	ID    bool    // hash is an identifier (so it can be an id selector)
}

func (t Token) String() string {
	switch t.Kind {
	case EOF:
		return ""
	case Ident:
		return t.Value
	case Function:
		return t.Value + "("
	case AtKeyword:
		return "@" + t.Value
	case Hash:
		return "#" + t.Value
	case String:
		return strconv.Quote(t.Value)
	case URL:
		return "url(" + t.Value + ")"
	case Delim:
		return t.Value
	case Number:
		return fmtNum(t.Num)
	case Percentage:
		return fmtNum(t.Num) + "%"
	case Dimension:
		return fmtNum(t.Num) + t.Unit
	case Whitespace:
		return " "
	}
	return [...]string{BadString: "<bad-string>", BadURL: "<bad-url>", CDO: "<!--", CDC: "-->", Colon: ":",
		Semicolon: ";", Comma: ",", LBracket: "[", RBracket: "]", LParen: "(", RParen: ")", LBrace: "{", RBrace: "}"}[t.Kind]
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

// Tokenize splits s into tokens, ending with EOF. It never fails: CSS
// error recovery turns anything malformed into some token.
func Tokenize(s string) []Token {
	z := tokenizer{s: preprocess(s)}
	var out []Token
	for {
		t := z.next()
		out = append(out, t)
		if t.Kind == EOF {
			return out
		}
	}
}

// preprocess normalizes newlines and replaces NUL and bad UTF-8 (§3.3).
func preprocess(s string) string {
	if strings.ContainsAny(s, "\r\f\x00") {
		s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n", "\x00", "\uFFFD").Replace(s)
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return s
}

type tokenizer struct {
	s string
	i int
}

func (z *tokenizer) peek(k int) byte {
	if z.i+k < len(z.s) {
		return z.s[z.i+k]
	}
	return 0
}

func isNameStart(c byte) bool {
	return 'a' <= c|0x20 && c|0x20 <= 'z' || c == '_' || c >= 0x80
}

func isName(c byte) bool { return isNameStart(c) || isDigit(c) || c == '-' }

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func isHex(c byte) bool { return isDigit(c) || 'a' <= c|0x20 && c|0x20 <= 'f' }

func isWS(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

// validEscape reports whether s[i:] starts a valid escape.
func validEscape(s string, i int) bool {
	return i+1 < len(s) && s[i] == '\\' && s[i+1] != '\n'
}

// startsIdent reports whether an identifier starts at s[i:] (§4.3.9).
func startsIdent(s string, i int) bool {
	at := func(k int) byte {
		if i+k < len(s) {
			return s[i+k]
		}
		return 0
	}
	switch c := at(0); {
	case c == '-':
		return isNameStart(at(1)) || at(1) == '-' || validEscape(s, i+1)
	case isNameStart(c):
		return true
	case c == '\\':
		return validEscape(s, i)
	}
	return false
}

// startsNumber reports whether a number starts at s[i:] (§4.3.10).
func startsNumber(s string, i int) bool {
	at := func(k int) byte {
		if i+k < len(s) {
			return s[i+k]
		}
		return 0
	}
	switch c := at(0); {
	case c == '+' || c == '-':
		return isDigit(at(1)) || at(1) == '.' && isDigit(at(2))
	case c == '.':
		return isDigit(at(1))
	default:
		return isDigit(c)
	}
}

func (z *tokenizer) next() Token {
	// Comments are dropped (§4.3.2).
	for strings.HasPrefix(z.s[z.i:], "/*") {
		if j := strings.Index(z.s[z.i+2:], "*/"); j >= 0 {
			z.i += j + 4
		} else {
			z.i = len(z.s)
		}
	}
	if z.i >= len(z.s) {
		return Token{Kind: EOF}
	}
	c := z.s[z.i]
	switch {
	case isWS(c):
		for z.i < len(z.s) && isWS(z.s[z.i]) {
			z.i++
		}
		return Token{Kind: Whitespace}
	case c == '"' || c == '\'':
		z.i++
		return z.str(c)
	case c == '#':
		if isName(z.peek(1)) || validEscape(z.s, z.i+1) {
			z.i++
			id := startsIdent(z.s, z.i)
			return Token{Kind: Hash, Value: z.name(), ID: id}
		}
	case c == '(':
		z.i++
		return Token{Kind: LParen}
	case c == ')':
		z.i++
		return Token{Kind: RParen}
	case c == '[':
		z.i++
		return Token{Kind: LBracket}
	case c == ']':
		z.i++
		return Token{Kind: RBracket}
	case c == '{':
		z.i++
		return Token{Kind: LBrace}
	case c == '}':
		z.i++
		return Token{Kind: RBrace}
	case c == ',':
		z.i++
		return Token{Kind: Comma}
	case c == ':':
		z.i++
		return Token{Kind: Colon}
	case c == ';':
		z.i++
		return Token{Kind: Semicolon}
	case c == '+' || c == '.':
		if startsNumber(z.s, z.i) {
			return z.numeric()
		}
	case c == '-':
		if startsNumber(z.s, z.i) {
			return z.numeric()
		}
		if strings.HasPrefix(z.s[z.i:], "-->") {
			z.i += 3
			return Token{Kind: CDC}
		}
		if startsIdent(z.s, z.i) {
			return z.identLike()
		}
	case c == '<':
		if strings.HasPrefix(z.s[z.i:], "<!--") {
			z.i += 4
			return Token{Kind: CDO}
		}
	case c == '@':
		if startsIdent(z.s, z.i+1) {
			z.i++
			return Token{Kind: AtKeyword, Value: z.name()}
		}
	case c == '\\':
		if validEscape(z.s, z.i) {
			return z.identLike()
		}
	case isDigit(c):
		return z.numeric()
	case isNameStart(c):
		return z.identLike()
	}
	// Anything else is a delim of one code point.
	r, n := utf8.DecodeRuneInString(z.s[z.i:])
	z.i += n
	return Token{Kind: Delim, Value: string(r)}
}

// escape consumes an escape after its backslash (§4.3.7).
func (z *tokenizer) escape() rune {
	if z.i >= len(z.s) {
		return utf8.RuneError
	}
	if isHex(z.s[z.i]) {
		j := z.i
		for j < len(z.s) && j-z.i < 6 && isHex(z.s[j]) {
			j++
		}
		v, _ := strconv.ParseUint(z.s[z.i:j], 16, 32)
		z.i = j
		if z.i < len(z.s) && isWS(z.s[z.i]) {
			z.i++
		}
		if v == 0 || v > utf8.MaxRune || 0xD800 <= v && v <= 0xDFFF {
			return utf8.RuneError
		}
		return rune(v)
	}
	r, n := utf8.DecodeRuneInString(z.s[z.i:])
	z.i += n
	return r
}

// name consumes an identifier's code points (§4.3.11).
func (z *tokenizer) name() string {
	var b strings.Builder
	for z.i < len(z.s) {
		c := z.s[z.i]
		switch {
		case isName(c):
			b.WriteByte(c)
			z.i++
		case validEscape(z.s, z.i):
			z.i++
			b.WriteRune(z.escape())
		default:
			return b.String()
		}
	}
	return b.String()
}

func (z *tokenizer) str(q byte) Token {
	var b strings.Builder
	for z.i < len(z.s) {
		c := z.s[z.i]
		switch {
		case c == q:
			z.i++
			return Token{Kind: String, Value: b.String()}
		case c == '\n':
			return Token{Kind: BadString} // the newline is left for the next token
		case c == '\\':
			z.i++
			if z.i < len(z.s) && z.s[z.i] == '\n' {
				z.i++ // an escaped newline continues the string
				continue
			}
			if z.i < len(z.s) {
				b.WriteRune(z.escape())
			}
		default:
			b.WriteByte(c)
			z.i++
		}
	}
	return Token{Kind: String, Value: b.String()}
}

func (z *tokenizer) numeric() Token {
	start := z.i
	isInt := true
	if c := z.s[z.i]; c == '+' || c == '-' {
		z.i++
	}
	for z.i < len(z.s) && isDigit(z.s[z.i]) {
		z.i++
	}
	if z.i+1 < len(z.s) && z.s[z.i] == '.' && isDigit(z.s[z.i+1]) {
		isInt = false
		z.i++
		for z.i < len(z.s) && isDigit(z.s[z.i]) {
			z.i++
		}
	}
	if z.i < len(z.s) && z.s[z.i]|0x20 == 'e' {
		j := z.i + 1
		if j < len(z.s) && (z.s[j] == '+' || z.s[j] == '-') {
			j++
		}
		if j < len(z.s) && isDigit(z.s[j]) {
			isInt = false
			for j < len(z.s) && isDigit(z.s[j]) {
				j++
			}
			z.i = j
		}
	}
	v, err := strconv.ParseFloat(z.s[start:z.i], 64)
	if err != nil { // out of range: clamp, as browsers do
		if strings.HasPrefix(z.s[start:], "-") {
			v = -1e308
		} else {
			v = 1e308
		}
	}
	if startsIdent(z.s, z.i) {
		return Token{Kind: Dimension, Num: v, Int: isInt, Unit: strings.ToLower(z.name())}
	}
	if z.i < len(z.s) && z.s[z.i] == '%' {
		z.i++
		return Token{Kind: Percentage, Num: v}
	}
	return Token{Kind: Number, Num: v, Int: isInt}
}

func (z *tokenizer) identLike() Token {
	name := z.name()
	if z.i < len(z.s) && z.s[z.i] == '(' {
		z.i++
		if strings.EqualFold(name, "url") {
			j := z.i
			for j < len(z.s) && isWS(z.s[j]) {
				j++
			}
			if j < len(z.s) && (z.s[j] == '"' || z.s[j] == '\'') {
				return Token{Kind: Function, Value: "url"} // url("...") is a function with a string
			}
			z.i = j
			return z.url()
		}
		return Token{Kind: Function, Value: strings.ToLower(name)}
	}
	return Token{Kind: Ident, Value: name}
}

// url consumes an unquoted url( ... ) (§4.3.6).
func (z *tokenizer) url() Token {
	var b strings.Builder
	for z.i < len(z.s) {
		c := z.s[z.i]
		switch {
		case c == ')':
			z.i++
			return Token{Kind: URL, Value: b.String()}
		case isWS(c):
			for z.i < len(z.s) && isWS(z.s[z.i]) {
				z.i++
			}
			if z.i >= len(z.s) || z.s[z.i] == ')' {
				if z.i < len(z.s) {
					z.i++
				}
				return Token{Kind: URL, Value: b.String()}
			}
			z.badURL()
			return Token{Kind: BadURL}
		case c == '"' || c == '\'' || c == '(' || c < 0x20 || c == 0x7f:
			z.badURL()
			return Token{Kind: BadURL}
		case c == '\\':
			if !validEscape(z.s, z.i) {
				z.badURL()
				return Token{Kind: BadURL}
			}
			z.i++
			b.WriteRune(z.escape())
		default:
			b.WriteByte(c)
			z.i++
		}
	}
	return Token{Kind: URL, Value: b.String()}
}

func (z *tokenizer) badURL() {
	for z.i < len(z.s) {
		if z.s[z.i] == ')' {
			z.i++
			return
		}
		if validEscape(z.s, z.i) {
			z.i++
			z.escape()
			continue
		}
		z.i++
	}
}
