package hl

import (
	"bytes"
	"flag"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// TestGolden highlights testdata/<lang>.in and compares with <lang>.golden.
// Review a change with: go test ./internal/hl -update && git diff
func TestGolden(t *testing.T) {
	ins, _ := filepath.Glob("testdata/*.in")
	if len(ins) != 8 {
		t.Fatalf("want one input per language, found %d", len(ins))
	}
	for _, in := range ins {
		lang := strings.TrimSuffix(filepath.Base(in), ".in")
		src, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		if !Known(lang) {
			t.Fatalf("%s: no highlighter", lang)
		}
		got := String(lang, string(src))
		golden := strings.TrimSuffix(in, ".in") + ".golden"
		if *update {
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s differs from %s:\n%s", lang, golden, got)
		}
		checkRoundTrip(t, lang, string(src), got)
	}
}

func TestLang(t *testing.T) {
	for name, want := range map[string]string{"a.go": "go", "x/B.MJS": "js", "s.css": "css", "i.htm": "html",
		"p.json": "json", "r.sh": "sh", "t.py": "py", "u.h": "c", "README": "", "a.md": ""} {
		if got := Lang(name); got != want {
			t.Errorf("Lang(%q) = %q, want %q", name, got, want)
		}
	}
	for _, a := range []string{"golang", "JavaScript", "bash", "python", "xml"} {
		if !Known(a) {
			t.Errorf("alias %q unknown", a)
		}
	}
	if got := String("cobol", "<a>&"); got != "&lt;a&gt;&amp;" {
		t.Errorf("unknown language should only escape: %q", got)
	}
}

// Spot checks of the classes, independent of the golden files.
func TestClasses(t *testing.T) {
	cases := []struct{ lang, src, want string }{
		{"go", "func", `<span class="k">func</span>`},
		{"go", "x // c\r\ny", `x <span class="c">// c` + "\r" + `</span>` + "\n" + `y`},
		{"go", "`a\r\nb`", `<span class="s">` + "`a\r\nb`" + `</span>`},
		{"js", "a/*x*/", `a<span class="c">/*x*/</span>`},
		{"js", "x1 + 1", `x1 + <span class="n">1</span>`},
		{"js", `"a\"b"`, `<span class="s">&quot;a\&quot;b&quot;</span>`},
		{"js", "'open\nx", `<span class="s">'open</span>` + "\n" + `x`},
		{"css", "@media", `<span class="k">@media</span>`},
		{"sh", "a#b #c", `a#b <span class="c">#c</span>`},
		{"sh", `'a\'`, `<span class="s">'a\'</span>`},
		{"py", "'''a\n'b'''", `<span class="s">'''a` + "\n" + `'b'''</span>`},
		{"c", "  #include", `  <span class="k">#include</span>`},
		{"html", "<a href=\"x\">if 1</a>", `&lt;<span class="k">a</span> href=<span class="s">&quot;x&quot;</span>&gt;if 1&lt;/<span class="k">a</span>&gt;`},
		{"json", "[true,1]", `[<span class="k">true</span>,<span class="n">1</span>]`},
	}
	for _, c := range cases {
		if got := String(c.lang, c.src); got != c.want {
			t.Errorf("%s %q:\n got  %s\n want %s", c.lang, c.src, got, c.want)
		}
	}
}

var (
	reSpan = regexp.MustCompile(`<span class="[kscn]">|</span>`)
	reTag  = regexp.MustCompile(`<`)
)

// checkRoundTrip: removing the spans and unescaping gives back the source,
// spans never nest, and nothing else looks like a tag.
func checkRoundTrip(t *testing.T, lang, src, out string) {
	t.Helper()
	depth := 0
	for _, m := range reSpan.FindAllString(out, -1) {
		if m == "</span>" {
			depth--
		} else {
			depth++
		}
		if depth < 0 || depth > 1 {
			t.Fatalf("%s: nested or unbalanced spans for %q:\n%s", lang, src, out)
		}
	}
	if depth != 0 {
		t.Fatalf("%s: unclosed span for %q:\n%s", lang, src, out)
	}
	plain := reSpan.ReplaceAllString(out, "")
	if reTag.MatchString(plain) {
		t.Fatalf("%s: unescaped < for %q:\n%s", lang, src, out)
	}
	if back := html.UnescapeString(plain); back != src && strings.ToValidUTF8(back, "") != strings.ToValidUTF8(src, "") {
		t.Fatalf("%s: text changed for %q:\n%q", lang, src, back)
	}
}

func FuzzHighlight(f *testing.F) {
	ins, _ := filepath.Glob("testdata/*.in")
	for _, in := range ins {
		b, _ := os.ReadFile(in)
		f.Add(strings.TrimSuffix(filepath.Base(in), ".in"), string(b))
	}
	f.Fuzz(func(t *testing.T, lang, src string) {
		checkRoundTrip(t, lang, src, String(lang, src))
	})
}

// The editor overlay highlights files up to 1 MiB on each change.
func BenchmarkHighlight1MiB(b *testing.B) {
	for _, lang := range []string{"go", "js"} {
		in, err := os.ReadFile("testdata/" + lang + ".in")
		if err != nil {
			b.Fatal(err)
		}
		src := []byte(strings.Repeat(string(in), 1<<20/len(in)+1))
		b.Run(lang, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			b.ReportAllocs()
			var out bytes.Buffer
			for b.Loop() {
				out.Reset()
				HTML(&out, lang, src)
			}
		})
	}
}
