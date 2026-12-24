package preview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const tag = `<script src="/.sumi/console.js" data-ui="http://127.0.0.1:5000"></script>`

func TestInjectAt(t *testing.T) {
	for page, want := range map[string]string{
		"<!doctype html><html><head><title>x</title>":     "<!doctype html><html><head>" + tag + "<title>x</title>",
		"<HTML lang=en><HEAD data-x='1'><meta charset=x>": "<HTML lang=en><HEAD data-x='1'>" + tag + "<meta charset=x>",
		"<html><body><p>no head":                          "<html>" + tag + "<body><p>no head",
		"<!DOCTYPE html>\n<p>no html, no head":            "<!DOCTYPE html>" + tag + "\n<p>no html, no head",
		"<p>a bare fragment":                              tag + "<p>a bare fragment",
		"\xEF\xBB\xBF<p>BOM first":                        "\xEF\xBB\xBF" + tag + "<p>BOM first",
		"<header>not a head</header>":                     tag + "<header>not a head</header>",
	} {
		at := injectAt([]byte(page))
		if got := page[:at] + tag + page[at:]; got != want {
			t.Errorf("%q:\n got  %q\n want %q", page, got, want)
		}
	}
}

func TestConsoleBridge(t *testing.T) {
	p := setup(t)
	dir := p.root.Dir()
	os.WriteFile(filepath.Join(dir, "nohead.html"), []byte("<p>hello</p><script>console.log(1)</script>\n"), 0o644)
	big := "<!doctype html><html><head><title>big</title></head><body>" + strings.Repeat("<p>filler</p>\n", 100000) + "</body></html>\n"
	os.WriteFile(filepath.Join(dir, "big.html"), []byte(big), 0o644)

	// Only on request: without the param the page is byte for byte the file.
	for page, file := range map[string]string{"/site/": "site/index.html", "/nohead.html": "nohead.html"} {
		b, _ := os.ReadFile(filepath.Join(dir, file))
		if w := get(p, "GET", page, "", ""); w.Body.String() != string(b) {
			t.Errorf("%s without %s was changed: %q", page, ConsoleParam, w.Body.String())
		}
	}
	w := get(p, "GET", "/nohead.html?sumi-console&_sumi=s1", "iframe", "")
	if w.Code != 200 || w.Body.String() != tag+"<p>hello</p><script>console.log(1)</script>\n" {
		t.Fatalf("a page with no <head>: %d %q", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	if got := p.Loaded("s1"); len(got) != 1 || got[0] != "nohead.html" {
		t.Errorf("the bridged page starts its loaded set: %v", got)
	}
	w = get(p, "GET", "/site/?sumi-console", "", "")
	if !strings.HasPrefix(w.Body.String(), tag+"<link") {
		t.Errorf("directory index: %q", w.Body.String())
	}
	w = get(p, "GET", "/big.html?sumi-console", "", "")
	if w.Body.String() != "<!doctype html><html><head>"+tag+big[len("<!doctype html><html><head>"):] {
		t.Errorf("a %d-byte page did not stream through whole (%d bytes)", len(big), w.Body.Len())
	}
	// Not HTML, missing, hidden: served as usual, untouched.
	if w := get(p, "GET", "/site/s.css?sumi-console", "", ""); w.Body.String() != "body{}" {
		t.Errorf("css: %q", w.Body.String())
	}
	if w := get(p, "GET", "/missing.html?sumi-console", "", ""); w.Code != 404 {
		t.Errorf("missing: %d", w.Code)
	}
	if w := get(p, "GET", Assets+"console.js", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "sumiConsole") {
		t.Errorf("console.js: %d", w.Code)
	}
	if w := get(p, "POST", "/nohead.html?sumi-console", "", ""); w.Code != 405 {
		t.Errorf("POST: %d", w.Code)
	}
}

// FuzzInjectAt: any page gets an insertion point inside it, never inside
// the <head ...> tag it chose.
func FuzzInjectAt(f *testing.F) {
	f.Add([]byte("<!doctype html><html><head><title>x</title>"))
	f.Add([]byte("<HEAD data-x='>'>"))
	f.Fuzz(func(t *testing.T, b []byte) {
		at := injectAt(b)
		if at < 0 || at > len(b) {
			t.Fatalf("insertion point %d outside %d bytes", at, len(b))
		}
		if at > 0 && b[at-1] != '>' && !(at == 3 && b[0] == 0xEF) {
			t.Fatalf("insertion at %d is not after a tag in %q", at, b)
		}
	})
}
