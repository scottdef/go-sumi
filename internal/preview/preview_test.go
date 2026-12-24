package preview

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"sumi/internal/root"
)

const (
	addr = "127.0.0.1:5001"
	ui   = "http://127.0.0.1:5000"
)

func setup(t *testing.T) *Preview {
	dir := t.TempDir()
	for p, s := range map[string]string{
		"site/index.html": `<link rel=stylesheet href=s.css><script type=module src=app.js></script>`,
		"site/s.css":      "body{}",
		"site/app.js":     "import './lib.js'",
		"site/lib.js":     "export {}",
		"site/other.html": "<p>other",
		"img.png":         "\x89PNG",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return New(r, addr, ui)
}

// get sends one request; dest is Sec-Fetch-Dest, ref the Referer.
func get(p *Preview, method, target, dest, ref string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+addr+target, nil)
	r.Host = addr
	if dest != "" {
		r.Header.Set("Sec-Fetch-Dest", dest)
	}
	if ref != "" {
		r.Header.Set("Referer", ref)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

func TestHeaders(t *testing.T) {
	p := setup(t)
	w := get(p, "GET", "/site/s.css", "", "")
	want := map[string]string{
		"Cross-Origin-Resource-Policy": "same-origin",
		"Content-Security-Policy":      "frame-ancestors " + ui,
		"X-Content-Type-Options":       "nosniff",
		"Cache-Control":                "no-store",
		"Content-Type":                 "text/css; charset=utf-8",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
	// static's listing sets its own CSP; frame-ancestors must survive it
	w = get(p, "GET", "/", "", "")
	if csp := w.Header().Get("Content-Security-Policy"); w.Code != 200 || csp != "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors "+ui {
		t.Errorf("listing CSP %q", csp)
	}
	if w := get(p, "GET", "/site/", "", ""); w.Code != 200 || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("dir index: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestMethodsAndHost(t *testing.T) {
	p := setup(t)
	for _, m := range []string{"PUT", "POST", "DELETE", "PATCH", "OPTIONS"} {
		if w := get(p, m, "/site/s.css", "", ""); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", m, w.Code)
		}
	}
	if w := get(p, "HEAD", "/site/s.css", "", ""); w.Code != 200 {
		t.Errorf("HEAD: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/site/s.css", nil)
	r.Host = "127.0.0.1:5000" // the UI's port: wrong origin
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("foreign Host: %d", w.Code)
	}
}

func TestLoadedSet(t *testing.T) {
	p := setup(t)
	page := "http://" + addr + "/site/index.html?" + Param + "=s1"
	get(p, "GET", "/site/index.html?"+Param+"=s1", "iframe", ui+"/")
	get(p, "GET", "/site/s.css", "style", page)
	get(p, "GET", "/site/app.js", "script", page)
	get(p, "GET", "/site/s.css", "style", page) // twice is still once
	get(p, "GET", "/site/nope.js", "script", page)
	if got, want := p.Loaded("s1"), []string{"site/index.html", "site/s.css", "site/app.js"}; !slices.Equal(got, want) {
		t.Fatalf("loaded %v, want %v", got, want)
	}
	// an ES module importing another: the Referer is the module, not the page
	get(p, "GET", "/site/lib.js", "script", "http://"+addr+"/site/app.js")
	if got := p.Loaded("s1"); len(got) != 4 || got[3] != "site/lib.js" {
		t.Fatalf("module chain: %v", got)
	}
	// unrelated traffic with no session is not tracked
	get(p, "GET", "/img.png", "image", "")
	get(p, "GET", "/img.png", "image", "http://evil.example/")
	if len(p.Loaded("s1")) != 4 {
		t.Fatalf("untracked request leaked in: %v", p.Loaded("s1"))
	}
	if a := p.Affected([]string{"site/s.css"}); !slices.Equal(a, []string{"s1"}) {
		t.Errorf("affected by s.css: %v", a)
	}
	if a := p.Affected([]string{"img.png"}); a != nil {
		t.Errorf("affected by img.png: %v", a)
	}
	// following a link inside the frame starts a new page for the same session
	get(p, "GET", "/site/other.html", "iframe", page)
	if got := p.Loaded("s1"); !slices.Equal(got, []string{"site/other.html"}) {
		t.Fatalf("after navigating: %v", got)
	}
	// a reload of the same URL resets to the page alone
	get(p, "GET", "/site/?"+Param+"=s1", "iframe", ui+"/")
	if got := p.Loaded("s1"); !slices.Equal(got, []string{"site/index.html"}) {
		t.Fatalf("after reload: %v", got)
	}
}

func TestBounds(t *testing.T) {
	p := setup(t)
	for i := range MaxSessions + 3 {
		get(p, "GET", "/site/index.html?"+Param+"=s"+strconv.Itoa(i), "iframe", "")
	}
	if len(p.sets) != MaxSessions || p.Loaded("s0") != nil || p.Loaded("s"+strconv.Itoa(MaxSessions+2)) == nil {
		t.Fatalf("%d sessions kept", len(p.sets))
	}
}
