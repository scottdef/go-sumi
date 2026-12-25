package tui

import (
	"strings"
	"testing"

	"sumi/internal/md"
)

func plain(lines []Line) string {
	var b strings.Builder
	for _, ln := range lines {
		for _, s := range ln {
			b.WriteString(s.Text)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func styleOf(lines []Line, text string) (Style, bool) {
	for _, ln := range lines {
		for _, s := range ln {
			if strings.Contains(s.Text, text) {
				return s.S, true
			}
		}
	}
	return Style{}, false
}

func TestHTMLText(t *testing.T) {
	for _, c := range []struct {
		name, in string
		width    int
		want     string
	}{
		{"wrap", "<p>the quick brown fox jumps over the lazy dog</p>", 16,
			"the quick brown\nfox jumps over\nthe lazy dog\n"},
		{"paragraphs", "<p>one</p>\n<p>two</p><div>three</div>", 20, "one\n\ntwo\n\nthree\n"}, // a <p> keeps its margin
		{"lists", "<ul><li>a</li><li>b<ul><li>c</li></ul></li></ul><ol start=3><li>x</li><li>y</li></ol>", 20,
			"• a\n• b\n  ◦ c\n\n3. x\n4. y\n"},
		{"list wrap", "<ul><li>alpha beta gamma</li></ul>", 12, "• alpha beta\n  gamma\n"},
		{"quote", "<blockquote><p>said</p><p>twice</p></blockquote>", 20, "│ said\n│\n│ twice\n"},
		{"gap before quote", "<p>before</p><blockquote><p>quoted</p></blockquote>", 20, "before\n\n│ quoted\n"},
		{"pre", "<pre><code>\nfunc f() {\n\treturn\n}\n</code></pre><p>after</p>", 20,
			"  func f() {\n      return\n  }\n\nafter\n"},
		{"links", `<p>see <a href="https://go.dev">Go</a> and <a href="#top">top</a>.</p>`, 30,
			"see Go[1] and top.\n\n[1] https://go.dev\n"},
		{"skip", "<head><title>T</title><style>p{}</style></head><script>alert(1)</script><p>body &amp; soul</p>", 20,
			"body & soul\n"},
		{"br hr", "a<br>b<hr>c", 8, "a\nb\n\n────────\n\nc\n"},
		{"image", `<p><img src="x.png" alt="a cat"> <img src=y></p>`, 30, "[image: a cat] [image]\n"},
		{"tasks", `<ul><li><input type="checkbox" checked disabled> done</li><li><input type="checkbox"> todo</li></ul>`, 20,
			"• [x] done\n• [ ] todo\n"},
		{"table", "<table><tr><th>Name</th><th>Size</th></tr><tr><td>a.go</td><td>12</td></tr><tr><td>long.md</td><td>3</td></tr></table>", 30,
			"Name    │ Size\n────────┼─────\na.go    │ 12\nlong.md │ 3\n"},
		{"open tags", "<p>one<p>two<li>three", 20, "one\n\ntwo\n\n• three\n"},
		{"long word", "<p>abcdefghijkl</p>", 8, "abcdefgh\nijkl\n"},
		{"controls", "<p>a\x1b[31mb</p>", 20, "a\uFFFD[31mb\n"},
		{"stray", "a < b and </nope> c", 20, "a < b and c\n"},
	} {
		got := plain(htmlText([]byte(c.in), c.width))
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestMarkdownStyles(t *testing.T) {
	src := "# Title\n\nSome *em* and **bold** and `code`.\n\n## Part\n\n```go\nfunc main() {}\n```\n"
	html := md.String(src, md.Options{Highlight: func(lang, code string) (string, bool) { return highlight(lang, code) }})
	lines := htmlText([]byte(html), 40)
	if got := plain(lines); got != "Title\n\nSome em and bold and code.\n\nPart\n\n  func main() {}\n" {
		t.Fatalf("text %q", got)
	}
	for _, c := range []struct {
		text string
		want Style
	}{
		{"Title", Style{A: Bold | Underline, FG: Magenta}},
		{"em", Style{A: Italic}},
		{"bold", Style{A: Bold}},
		{"code", Style{FG: Yellow}},
		{"Part", Style{A: Bold, FG: Cyan}},
		{"func", Style{A: Bold, FG: Blue}},
	} {
		if s, ok := styleOf(lines, c.text); !ok || s != c.want {
			t.Errorf("%q styled %+v, want %+v", c.text, s, c.want)
		}
	}
}

func FuzzHTMLText(f *testing.F) {
	f.Add([]byte("<table><tr><td>a<table><td>b</table></td></tr></table><ul><li><pre>\tx</pre>"), uint8(20))
	f.Add([]byte("<blockquote><blockquote><ol><li><a href=x>y</a>"), uint8(9))
	f.Fuzz(func(t *testing.T, src []byte, w uint8) {
		width := int(w)%120 + 8
		lines := htmlText(src, width)
		if len(lines) > maxLines+maxLinks+2 {
			t.Fatalf("%d lines", len(lines))
		}
		for i, ln := range lines {
			if n := spansWidth(ln); n > width {
				t.Fatalf("line %d is %d cells, width %d: %q", i, n, width, plain([]Line{ln}))
			}
		}
	})
}
