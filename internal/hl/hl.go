// Package hl highlights source code as HTML: keywords, strings, comments and
// numbers become <span class="k|s|c|n">, and everything else is escaped text.
package hl

import (
	"bytes"
	"go/scanner"
	"go/token"
	"path"
	"strings"
)

// Lang names the highlighter for a file, or "" when there is none.
func Lang(name string) string {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".go":
		return "go"
	case ".js", ".mjs", ".cjs", ".ts":
		return "js"
	case ".css":
		return "css"
	case ".html", ".htm", ".svg", ".xml":
		return "html"
	case ".json", ".map", ".webmanifest":
		return "json"
	case ".sh", ".bash":
		return "sh"
	case ".py":
		return "py"
	case ".c", ".h":
		return "c"
	}
	return ""
}

// Langs lists what HTML accepts, with common aliases from code fences.
var aliases = map[string]string{
	"go": "go", "golang": "go", "js": "js", "javascript": "js", "mjs": "js", "ts": "js", "typescript": "js",
	"css": "css", "html": "html", "xml": "html", "svg": "html", "json": "json",
	"sh": "sh", "bash": "sh", "shell": "sh", "console": "sh", "py": "py", "python": "py", "c": "c", "h": "c",
}

// Known reports whether lang (a name or a fence alias) has a highlighter.
func Known(lang string) bool { _, ok := aliases[strings.ToLower(lang)]; return ok }

// HTML writes src highlighted as lang into b. An unknown lang is escaped text.
func HTML(b *bytes.Buffer, lang string, src []byte) {
	switch l := aliases[strings.ToLower(lang)]; {
	case l == "go":
		goHTML(b, src)
	case specs[l] != nil:
		lex(b, specs[l], src)
	default:
		esc(b, src)
	}
}

// String is HTML for a string.
func String(lang, src string) string {
	var b bytes.Buffer
	HTML(&b, lang, []byte(src))
	return b.String()
}

func esc(b *bytes.Buffer, s []byte) {
	for len(s) > 0 {
		i := bytes.IndexAny(s, `&<>"`)
		if i < 0 {
			b.Write(s)
			return
		}
		b.Write(s[:i])
		switch s[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		}
		s = s[i+1:]
	}
}

func span(b *bytes.Buffer, class byte, s []byte) {
	if len(s) == 0 {
		return
	}
	b.WriteString(`<span class="`)
	b.WriteByte(class)
	b.WriteString(`">`)
	esc(b, s)
	b.WriteString("</span>")
}

// goHTML uses go/scanner. Span ends come from the source, not from the
// literal: the scanner drops \r from comments and raw strings.
func goHTML(b *bytes.Buffer, src []byte) {
	fset := token.NewFileSet()
	f := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(f, src, func(token.Position, string) {}, scanner.ScanComments)
	last := 0
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		off := f.Offset(pos)
		if off < last || off >= len(src) {
			continue
		}
		var class byte
		end := off + len(lit)
		switch {
		case tok == token.COMMENT:
			class = 'c'
			if bytes.HasPrefix(src[off:], []byte("//")) {
				end = lineEnd(src, off)
			} else {
				end = closeAt(src, off+2, "*/")
			}
		case tok.IsKeyword():
			class, end = 'k', off+len(tok.String())
		case tok == token.STRING && src[off] == '`':
			class, end = 's', closeAt(src, off+1, "`")
		case tok == token.STRING || tok == token.CHAR:
			class = 's'
		case tok == token.INT || tok == token.FLOAT || tok == token.IMAG:
			class = 'n'
		default:
			continue
		}
		end = min(end, len(src))
		esc(b, src[last:off])
		span(b, class, src[off:end])
		last = end
	}
	esc(b, src[last:])
}

// lineEnd is the offset of the '\n' that ends the line at i, or len(s).
func lineEnd(s []byte, i int) int {
	if j := bytes.IndexByte(s[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(s)
}

// closeAt is the offset just past the first end at or after i, or len(s).
func closeAt(s []byte, i int, end string) int {
	if i > len(s) {
		return len(s)
	}
	if j := bytes.Index(s[i:], []byte(end)); j >= 0 {
		return i + j + len(end)
	}
	return len(s)
}
