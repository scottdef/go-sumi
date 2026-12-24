package md

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"testing"
)

// GFM extensions, with expected output from the GFM spec's examples.
func TestGFM(t *testing.T) {
	const thead = "<table>\n<thead>\n<tr>\n"
	cases := []struct{ name, md, html string }{
		{"table", "| foo | bar |\n| --- | --- |\n| baz | bim |\n",
			thead + "<th>foo</th>\n<th>bar</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>baz</td>\n<td>bim</td>\n</tr>\n</tbody>\n</table>\n"},
		{"alignment", "| abc | defghi |\n:-: | -----------:\nbar | baz\n",
			thead + "<th align=\"center\">abc</th>\n<th align=\"right\">defghi</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td align=\"center\">bar</td>\n<td align=\"right\">baz</td>\n</tr>\n</tbody>\n</table>\n"},
		{"escaped pipes", "| f\\|oo  |\n| ------ |\n| b `\\|` az |\n| b **\\|** im |\n",
			thead + "<th>f|oo</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>b <code>|</code> az</td>\n</tr>\n<tr>\n<td>b <strong>|</strong> im</td>\n</tr>\n</tbody>\n</table>\n"},
		{"ended by a block quote", "| abc | def |\n| --- | --- |\n| bar | baz |\n> bar\n",
			thead + "<th>abc</th>\n<th>def</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>bar</td>\n<td>baz</td>\n</tr>\n</tbody>\n</table>\n<blockquote>\n<p>bar</p>\n</blockquote>\n"},
		{"ended by a blank line", "| abc | def |\n| --- | --- |\n| bar | baz |\nbar\n\nbar\n",
			thead + "<th>abc</th>\n<th>def</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>bar</td>\n<td>baz</td>\n</tr>\n<tr>\n<td>bar</td>\n<td></td>\n</tr>\n</tbody>\n</table>\n<p>bar</p>\n"},
		{"header and delimiter disagree", "| abc | def |\n| --- |\n| bar |\n", "<p>| abc | def |\n| --- |\n| bar |</p>\n"},
		{"short and long rows", "| abc | def |\n| --- | --- |\n| bar |\n| bar | baz | boo |\n",
			thead + "<th>abc</th>\n<th>def</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>bar</td>\n<td></td>\n</tr>\n<tr>\n<td>bar</td>\n<td>baz</td>\n</tr>\n</tbody>\n</table>\n"},
		{"no body", "| abc | def |\n| --- | --- |\n", thead + "<th>abc</th>\n<th>def</th>\n</tr>\n</thead>\n</table>\n"},
		{"paragraph above the table", "intro\n| a | b |\n|---|---|\n",
			"<p>intro</p>\n" + thead + "<th>a</th>\n<th>b</th>\n</tr>\n</thead>\n</table>\n"},
		{"setext is not a table", "Foo\n---\n", "<h2>Foo</h2>\n"},
		{"task list", "- [ ] foo\n- [x] bar\n",
			"<ul>\n<li><input disabled=\"\" type=\"checkbox\"> foo</li>\n<li><input checked=\"\" disabled=\"\" type=\"checkbox\"> bar</li>\n</ul>\n"},
		{"nested task list", "- [x] foo\n  - [ ] bar\n  - [x] baz\n- [ ] bim\n",
			"<ul>\n<li><input checked=\"\" disabled=\"\" type=\"checkbox\"> foo\n<ul>\n<li><input disabled=\"\" type=\"checkbox\"> bar</li>\n<li><input checked=\"\" disabled=\"\" type=\"checkbox\"> baz</li>\n</ul>\n</li>\n<li><input disabled=\"\" type=\"checkbox\"> bim</li>\n</ul>\n"},
		{"loose task list", "- [ ] a\n\n- [X] b\n",
			"<ul>\n<li>\n<p><input disabled=\"\" type=\"checkbox\"> a</p>\n</li>\n<li>\n<p><input checked=\"\" disabled=\"\" type=\"checkbox\"> b</p>\n</li>\n</ul>\n"},
		{"not a task", "- [ ]\n- [y] no\n", "<ul>\n<li>[ ]</li>\n<li>[y] no</li>\n</ul>\n"},
		{"strikethrough", "~~Hi~~ Hello, ~there~ world!\n", "<p><del>Hi</del> Hello, <del>there</del> world!</p>\n"},
		{"strikethrough across paragraphs", "This ~~has a\n\nnew paragraph~~.\n", "<p>This ~~has a</p>\n<p>new paragraph~~.</p>\n"},
		{"three tildes", "This will ~~~not~~~ strike.\n", "<p>This will ~~~not~~~ strike.</p>\n"},
		{"mismatched tildes", "~a~~ ~~b~\n", "<p>~a~~ ~~b~</p>\n"},
	}
	for _, c := range cases {
		if got := String(c.md, Options{}); got != c.html {
			t.Errorf("%s:\n--- md\n%s--- want\n%s--- got\n%s", c.name, c.md, c.html, got)
		}
	}
}

func TestOptions(t *testing.T) {
	src := "# Title\n\ntext <b>raw</b> [x](javascript:alert(1)) ![i](data:image/png;base64,AA)\n\n<div>block</div>\n\n- a\n\n```go\nx\n```\n"
	got := String(src, Options{Lines: true, Safe: true})
	for _, want := range []string{`<h1 data-line="1">Title</h1>`, `<p data-line="3">`, `<a href="">x</a>`,
		`<img src="data:image/png;base64,AA" alt="i" />`, "<!-- raw HTML omitted -->", `<ul data-line="7">`,
		`<pre data-line="9"><code class="language-go">x`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, "<b>") || strings.Contains(got, "<div>") || strings.Contains(got, "javascript:") {
		t.Errorf("Safe let something through:\n%s", got)
	}
	if got := String("<b>x</b>\n", Options{}); got != "<p><b>x</b></p>\n" {
		t.Errorf("raw HTML should pass through by default: %q", got)
	}
}

func TestHighlightHook(t *testing.T) {
	hl := func(lang, code string) (string, bool) {
		if lang != "go" {
			return "", false
		}
		return "<b>" + strings.TrimSpace(code) + "</b>\n", true
	}
	got := String("```go\nx\n```\n```sh\n<y>\n```\n", Options{Highlight: hl})
	want := "<pre><code class=\"language-go\"><b>x</b>\n</code></pre>\n<pre><code class=\"language-sh\">&lt;y&gt;\n</code></pre>\n"
	if got != want {
		t.Fatalf("%q", got)
	}
}

// Definitions may come after their use: the first pass collects them.
func TestRefsAfterUse(t *testing.T) {
	got := String("[a] and [b][]\n\n[a]: /one\n[b]: /two \"T\"\n[a]: /ignored\n", Options{})
	if want := "<p><a href=\"/one\">a</a> and <a href=\"/two\" title=\"T\">b</a></p>\n"; got != want {
		t.Fatalf("%q", got)
	}
}

func TestLongLine(t *testing.T) {
	err := Render(io.Discard, bytes.NewReader(bytes.Repeat([]byte("a"), MaxLine+1)), Options{})
	if err == nil {
		t.Fatal("a line over MaxLine rendered")
	}
}

var reTag = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)[^>]*>`)

// balanced checks that every tag the renderer wrote is closed in order.
func balanced(h string) bool {
	var stack []string
	for _, m := range reTag.FindAllStringSubmatch(h, -1) {
		name := strings.ToLower(m[2])
		switch {
		case name == "hr" || name == "br" || name == "img" || name == "input":
		case m[1] == "":
			stack = append(stack, name)
		case len(stack) == 0 || stack[len(stack)-1] != name:
			return false
		default:
			stack = stack[:len(stack)-1]
		}
	}
	return len(stack) == 0
}

// FuzzRender: any input renders without panicking, and (with raw HTML off)
// every tag is balanced.
func FuzzRender(f *testing.F) {
	for _, e := range loadSpec(f) {
		f.Add(e.Markdown)
	}
	f.Add("| a | b |\n|---|:-:|\n| c | d |\n- [x] t\n~~s~~")
	f.Fuzz(func(t *testing.T, s string) {
		h := String(s, Options{Safe: true, Lines: true})
		if !balanced(h) {
			t.Fatalf("unbalanced tags for %q:\n%s", s, h)
		}
	})
}

func doc1MiB() []byte {
	sample := "# Heading with *emphasis*\n\nA paragraph with **strong**, `code`, a [link](http://example.com \"t\"), " +
		"an ![image](a.png), and ~~struck~~ text that runs on\nacross a soft break and a hard  \nbreak &amp; entities &copy;.\n\n" +
		"> quoted\n> > nested\n\n- item one\n- item [ref][r]\n  1. nested\n  2. ordered\n- [x] done\n\n" +
		"```go\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n\n    indented code\n\n| a | b |\n|:--|--:|\n| 1 | 2 |\n\n<div>raw</div>\n\n---\n\n[r]: /ref\n"
	var b bytes.Buffer
	for b.Len() < 1<<20 {
		b.WriteString(sample)
	}
	return b.Bytes()
}

func BenchmarkRender1MiB(b *testing.B) {
	doc := doc1MiB()
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		if err := Render(io.Discard, bytes.NewReader(doc), Options{Lines: true}); err != nil {
			b.Fatal(err)
		}
	}
}
