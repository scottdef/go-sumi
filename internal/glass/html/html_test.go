package html

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sumi/internal/md"
)

func fragment(t testing.TB, s string) string {
	t.Helper()
	body, err := ParseFragment(strings.NewReader(s))
	if err != nil {
		t.Fatalf("ParseFragment(%q): %v", s, err)
	}
	var b strings.Builder
	RenderChildren(&b, body)
	return b.String()
}

func document(t testing.TB, s string) string {
	t.Helper()
	doc, err := Parse(strings.NewReader(s))
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	var b strings.Builder
	Render(&b, doc)
	return b.String()
}

// rawHTMLSections pass hand-written HTML through Markdown untouched, and
// that HTML is often malformed on purpose, so a parser rightly changes it.
var rawHTMLSections = map[string]bool{"HTML blocks": true, "Raw HTML": true}

// TestSpecCorpus parses the HTML of every CommonMark example. Where md
// wrote the HTML itself, rendering the tree must give back the same bytes;
// everywhere, a second parse of the rendering must change nothing.
func TestSpecCorpus(t *testing.T) {
	b, err := os.ReadFile("../../md/testdata/spec.json")
	if err != nil {
		t.Fatal(err)
	}
	var ex []struct {
		Markdown, HTML, Section string
		Example                 int
	}
	if err := json.Unmarshal(b, &ex); err != nil {
		t.Fatal(err)
	}
	exact := 0
	for _, e := range ex {
		got := fragment(t, e.HTML)
		if again := fragment(t, got); again != got {
			t.Errorf("example %d (%s): not a fixpoint:\n first %q\nsecond %q", e.Example, e.Section, got, again)
		}
		if rawHTMLSections[e.Section] || strings.Contains(e.Markdown, "<") && strings.Contains(e.HTML, "<"+firstTag(e.Markdown)) {
			continue
		}
		exact++
		if got != e.HTML {
			t.Errorf("example %d (%s):\n  md %q\n got %q", e.Example, e.Section, e.HTML, got)
		}
	}
	t.Logf("%d examples, %d compared byte for byte", len(ex), exact)
	if exact < 550 {
		t.Errorf("only %d examples compared exactly", exact)
	}
}

// firstTag is the name of the first tag-like thing in a Markdown source,
// so examples whose output carries raw HTML through can be told apart.
func firstTag(s string) string {
	i := strings.IndexByte(s, '<')
	j := i + 1
	for j < len(s) && (isAlpha(s[j]) || s[j] == '/' || s[j] == '!' || ('0' <= s[j] && s[j] <= '9')) {
		j++
	}
	return strings.TrimPrefix(strings.ToLower(s[i+1:j]), "/")
}

// TestSumiDocs renders sumi's own docs through md: glass shows them, and
// they must survive the trip exactly.
func TestSumiDocs(t *testing.T) {
	files, _ := filepath.Glob("../../../docs/*.md")
	if len(files) == 0 {
		t.Fatal("no docs found")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out := md.String(string(src), md.Options{})
		if got := fragment(t, out); got != out {
			i := 0
			for i < len(got) && i < len(out) && got[i] == out[i] {
				i++
			}
			lo := max(0, i-60)
			t.Errorf("%s differs at byte %d:\n  md …%q\n got …%q", f, i, out[lo:min(len(out), i+60)], got[lo:min(len(got), i+60)])
		}
	}
}

func TestDocuments(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"empty", "", "<html><head></head><body></body></html>"},
		{"implied structure", "<title>T</title><p>x", "<html><head><title>T</title></head><body><p>x</p></body></html>"},
		{"doctype and comments", "<!doctype HTML><!--a--><html lang=en><head><meta charset=utf-8></head><body>b</body></html><!--z-->",
			`<!DOCTYPE html><!--a--><html lang="en"><head><meta charset="utf-8"></head><body>b<!--z--></body></html>`},
		{"head text starts the body", "<title>x</title>hello", "<html><head><title>x</title></head><body>hello</body></html>"},
		{"style kept raw", "<style>a > b { x: '&amp;' }</style>", "<html><head><style>a > b { x: '&amp;' }</style></head><body></body></html>"},
		{"title is rcdata", "<title>a &amp; <b></title>", "<html><head><title>a &amp; &lt;b&gt;</title></head><body></body></html>"},
		{"script dropped", "<p>a<script>document.write('<p>x')</script>b", "<html><head></head><body><p>a<script></script>b</p></body></html>"},
		{"empty script", "<script></script><p>a", "<html><head><script></script></head><body><p>a</p></body></html>"},
		{"script in head", "<script>if (a<b) x()</script><p>c", "<html><head><script></script></head><body><p>c</p></body></html>"},
		{"second body merges", `<body a=1><p>x<body a=2 b=3>`, `<html><head></head><body a="1" b="3"><p>x</p></body></html>`},
	} {
		if got := document(t, c.in); got != c.want {
			t.Errorf("%s:\n  in %q\n got %q\nwant %q", c.name, c.in, got, c.want)
		}
	}
}

func TestFragments(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"p closes p", "<p>a<p>b", "<p>a</p><p>b</p>"},
		{"div closes p", "<p>a<div>b</div>", "<p>a</p><div>b</div>"},
		{"stray </p>", "a</p>b", "a<p></p>b"},
		{"li closes li", "<ul><li>a<li>b</ul>", "<ul><li>a</li><li>b</li></ul>"},
		{"nested list keeps li", "<ul><li>a<ul><li>b</ul><li>c</ul>", "<ul><li>a<ul><li>b</li></ul></li><li>c</li></ul>"},
		{"dd dt", "<dl><dt>a<dd>b<dt>c</dl>", "<dl><dt>a</dt><dd>b</dd><dt>c</dt></dl>"},
		{"heading closes heading", "<h1>a<h2>b", "<h1>a</h1><h2>b</h2>"},
		{"misnested inline", "<b>a<i>b</b>c</i>", "<b>a<i>b</i></b>c"},
		{"a closes a", `<a href=1>x<a href=2>y`, `<a href="1">x</a><a href="2">y</a>`},
		{"implied tbody and tr", "<table><td>a<td>b<tr><td>c</table>", "<table><tbody><tr><td>a</td><td>b</td></tr><tr><td>c</td></tr></tbody></table>"},
		{"thead then tbody", "<table><thead><tr><th>h<tbody><tr><td>d</table>", "<table><thead><tr><th>h</th></tr></thead><tbody><tr><td>d</td></tr></tbody></table>"},
		{"foster text", "<table>x<tr><td>a</table>", "x<table><tbody><tr><td>a</td></tr></tbody></table>"},
		{"foster element", "<table><b>x</b><tr><td>a</table>", "<b>x</b><table><tbody><tr><td>a</td></tr></tbody></table>"},
		{"table in cell", "<table><td><table><td>i</table>o</table>", "<table><tbody><tr><td><table><tbody><tr><td>i</td></tr></tbody></table>o</td></tr></tbody></table>"},
		{"pre drops one newline", "<pre>\n\nx</pre>", "<pre>\n\nx</pre>"},
		{"void with end tag", "a<br>b</br>c<img src=x>", `a<br />b<br />c<img src="x" />`},
		{"attributes", `<a HREF='x"y' title=a&amp;b data-x disabled=>t</a>`, `<a href="x&quot;y" title="a&amp;b" data-x="" disabled="">t</a>`},
		{"duplicate attribute", `<p a=1 a=2>`, `<p a="1"></p>`},
		{"entities", "&lt;&copy;&#x41;&#66;&amp &nosuch;", "&lt;©AB&amp; &amp;nosuch;"},
		{"lone <", "a < b <3 <", "a &lt; b &lt;3 &lt;"},
		{"bogus comment", "<?php x ?>a<!x>b</ >c", "<!--?php x ?-->a<!--x-->b<!-- -->c"},
		{"crlf", "a\r\nb\rc", "a\nb\nc"},
		{"nul and bad utf-8", "a\x00b\xffc", "a\uFFFDb\uFFFDc"},
		{"unclosed tag at eof", "<p>a<b", "<p>a<b></b></p>"},
		{"textarea rcdata", "<textarea><b>&amp;</textarea>", "<textarea>&lt;b&gt;&amp;</textarea>"},
		{"plaintext", "<plaintext><b>a</b>", "<plaintext><b>a</b></plaintext>"},
		{"svg self-closing", `<svg><circle r=1 /><g></g></svg>x`, `<svg><circle r="1"></circle><g></g></svg>x`},
		{"option closes option", "<select><option>a<option>b</select>", "<select><option>a</option><option>b</option></select>"},
		{"button closes button", "<button>a<button>b", "<button>a</button><button>b</button>"},
		{"form in form ignored", "<form><form>a</form>", "<form>a</form>"},
		{"comment forms", "<!---->a<!-->b<!--->c<!--x--!>d", "<!---->a<!---->b<!---->c<!--x-->d"},
	} {
		if got := fragment(t, c.in); got != c.want {
			t.Errorf("%s:\n  in %q\n got %q\nwant %q", c.name, c.in, got, c.want)
		}
	}
}

func depth(n *Node) int {
	d := 0
	for c := n.FirstChild; c != nil; c = c.Next {
		d = max(d, depth(c))
	}
	return d + 1
}

func count(n *Node) int {
	k := 1
	for c := n.FirstChild; c != nil; c = c.Next {
		k += count(c)
	}
	return k
}

func TestLimits(t *testing.T) {
	deep := strings.Repeat("<div>", 10000) + "x"
	doc, err := Parse(strings.NewReader(deep))
	if err != nil {
		t.Fatal(err)
	}
	if d := depth(doc); d > DefaultLimits.MaxDepth+2 {
		t.Errorf("depth %d, want ≤ %d", d, DefaultLimits.MaxDepth+2)
	}

	many := strings.Repeat("<br>", 1000)
	doc, err = ParseLimits(strings.NewReader(many), Limits{MaxNodes: 100})
	if !errors.Is(err, ErrLimit) {
		t.Errorf("node cap: err %v, want ErrLimit", err)
	}
	if n := count(doc); n > 101 {
		t.Errorf("node cap: %d nodes, want ≤ 101", n)
	}

	big := strings.Repeat("a", 5000)
	doc, err = ParseLimits(strings.NewReader(big), Limits{MaxBytes: 1000})
	if !errors.Is(err, ErrLimit) {
		t.Errorf("byte cap: err %v, want ErrLimit", err)
	}
	if got := doc.Find("body").TextContent(); len(got) != 1000 {
		t.Errorf("byte cap: kept %d bytes, want 1000", len(got))
	}
	if _, err := ParseLimits(strings.NewReader(big), Limits{MaxBytes: 5000}); err != nil {
		t.Errorf("exactly at the byte cap: %v", err)
	}
}

func TestReadError(t *testing.T) {
	_, err := Parse(errReader{})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestHelpers(t *testing.T) {
	doc, _ := Parse(strings.NewReader(`<p class=x>a <b>b</b></p>`))
	p := doc.Find("p")
	if v, ok := p.Get("class"); !ok || v != "x" {
		t.Errorf("Get = %q %v", v, ok)
	}
	if _, ok := p.Get("id"); ok {
		t.Error("Get(id) found")
	}
	if p.TextContent() != "a b" || !p.Is("div", "p") || p.Is("b") {
		t.Error("TextContent or Is")
	}
	if doc.Find("table") != nil {
		t.Error("Find(table)")
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"<p>a<b>c</p>", "<table><td>x<table>y", "<!--", "<a href='", "<svg><math>", "<title>", "&#x110000;", strings.Repeat("<li>", 50)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l := Limits{MaxNodes: 2000, MaxDepth: 64, MaxBytes: 1 << 16}
		doc, err := ParseLimits(strings.NewReader(s), l)
		if err != nil && !errors.Is(err, ErrLimit) {
			t.Fatal(err)
		}
		if n := count(doc); n > l.MaxNodes+4 {
			t.Fatalf("%d nodes over the cap", n)
		}
		if d := depth(doc); d > l.MaxDepth+3 {
			t.Fatalf("depth %d over the cap", d)
		}
		var b strings.Builder
		if err := Render(&b, doc); err != nil {
			t.Fatal(err)
		}
		if _, err := ParseLimits(strings.NewReader(b.String()), Limits{MaxNodes: 1 << 20, MaxDepth: 1 << 10, MaxBytes: 1 << 24}); err != nil {
			t.Fatal(err)
		}
	})
}

func BenchmarkTasksDoc(b *testing.B) {
	src, err := os.ReadFile("../../../docs/TASKS.md")
	if err != nil {
		b.Fatal(err)
	}
	out := md.String(string(src), md.Options{})
	b.SetBytes(int64(len(out)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		doc, _ := Parse(strings.NewReader(out))
		if i == 0 {
			b.ReportMetric(float64(count(doc)), "nodes")
		}
	}
}
