package preview

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMarkdownRender(t *testing.T) {
	p := setup(t)
	dir := p.root.Dir()
	os.WriteFile(filepath.Join(dir, "doc.md"), []byte("# Title <x>\n\ntext ![i](img.png)\n\n```go\nfunc f() {}\n```\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".secret.md"), []byte("# no\n"), 0o644)

	w := get(p, "GET", "/doc.md?render&_sumi=s1", "iframe", "")
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		`<title>doc.md</title>`, `<script src="/.sumi/md.js" data-ui="http://127.0.0.1:5000" defer>`,
		`<h1 data-line="1">Title <x></h1>`, // raw HTML passes through on the preview origin
		`<img src="img.png" alt="i" />`,
		`<code class="language-go"><span class="k">func</span> f() {}`,
		"</main>\n</body>\n</html>\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in\n%s", want, body)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); csp != "frame-ancestors "+ui {
		t.Errorf("CSP %q", csp)
	}
	// The rendered page starts s1's set; its image joins via the Referer.
	get(p, "GET", "/img.png", "image", "http://"+addr+"/doc.md?render&_sumi=s1")
	if got := p.Loaded("s1"); !slices.Equal(got, []string{"doc.md", "img.png"}) {
		t.Errorf("loaded set %v", got)
	}
	if got := p.Affected([]string{"doc.md"}); !slices.Equal(got, []string{"s1"}) {
		t.Errorf("Affected %v", got)
	}

	// Without ?render the file is served as itself.
	if w := get(p, "GET", "/doc.md", "", ""); !strings.HasPrefix(w.Header().Get("Content-Type"), "text/markdown") || !strings.HasPrefix(w.Body.String(), "# Title") {
		t.Errorf("raw .md: %q %q", w.Header().Get("Content-Type"), w.Body.String())
	}
	for target, code := range map[string]int{
		"/.secret.md?render": 404, "/missing.md?render": 404, "/site?render": 200, // not markdown: static's redirect or listing
		"/../x.md?render": 404,
	} {
		if w := get(p, "GET", target, "", ""); w.Code != code && !(target == "/site?render" && w.Code == 301) {
			t.Errorf("%s: %d, want %d", target, w.Code, code)
		}
	}
	if w := get(p, "POST", "/doc.md?render", "", ""); w.Code != 405 {
		t.Errorf("POST render: %d", w.Code)
	}
	req := httptest.NewRequest("GET", "http://"+addr+"/doc.md?render", nil)
	req.Host = "evil.example:5001"
	fw := httptest.NewRecorder()
	p.ServeHTTP(fw, req)
	if fw.Code != 403 {
		t.Errorf("foreign Host: %d", fw.Code)
	}
	if w := get(p, "HEAD", "/doc.md?render", "", ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("HEAD: %d, %d bytes", w.Code, w.Body.Len())
	}
}

func TestAssets(t *testing.T) {
	p := setup(t)
	for n, ct := range map[string]string{"md.js": "text/javascript", "md.css": "text/css"} {
		w := get(p, "GET", Assets+n, "script", "http://"+addr+"/doc.md?render&_sumi=s1")
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), ct) || w.Header().Get("ETag") == "" {
			t.Errorf("%s: %d %q", n, w.Code, w.Header().Get("Content-Type"))
		}
	}
	if w := get(p, "GET", Assets+"nope.js", "", ""); w.Code != 404 {
		t.Errorf("unknown asset: %d", w.Code)
	}
	if got := p.Loaded("s1"); len(got) != 0 {
		t.Errorf("assets joined a loaded set: %v", got)
	}
}
