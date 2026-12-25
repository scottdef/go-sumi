package tui

import (
	"bytes"
	"testing"
	"time"
)

// Hostile pages at the preview's size cap must still lay out quickly.
func TestHTMLTextWorstCases(t *testing.T) {
	big := func(s string) []byte { return bytes.Repeat([]byte(s), MaxPreview/len(s)) }
	for name, src := range map[string][]byte{
		"unclosed end tags": big("</a "),
		"unclosed lt":       big("< a"),
		"one huge cell":     append([]byte("<table><tr><td>"), big("word ")...),
		"many cells":        big("<td>x"),
		"deep quotes":       append(bytes.Repeat([]byte("<blockquote>"), 300), big("text text\n")...),
		"many items":        big("<li>item"),
		"many tags":         big("<b>"),
		"long pre":          append([]byte("<pre>"), big("x")...),
		"many links":        big(`<a href="x">y</a>`),
		"raw text":          big("<title>"),
		"entities":          big("&amp;&lt;&#x41;"),
		"attrs":             append([]byte("<a "), big(`k="v" `)...),
	} {
		start := time.Now()
		lines := htmlText(src, 80)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: %v for %d KiB (%d lines)", name, d, len(src)>>10, len(lines))
		}
	}
}
