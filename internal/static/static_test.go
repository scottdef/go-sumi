package static

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sumi/internal/root"
)

const addr = "127.0.0.1:8080"

func tree(t *testing.T) *root.Root {
	dir, outside := t.TempDir(), t.TempDir()
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	// A Unix name can't hold "/", so "</script>" can't appear; these are the
	// closest legal hostile names.
	write("<script>alert(1)<script>.html", "x")
	write(`"><img src=x onerror=alert(1)>.html`, "x")
	write("javascript:alert(1)", "x")
	write("site/index.html", "<h1>site</h1>")
	write("site/app.js", "console.log(1)")
	write("app/index.html", "<p>spa</p>")
	write("docs/a b.md", "# a")
	write(".env", "SECRET=1")
	write(".git/config", "[core]")
	write(".well-known/security.txt", "Contact: x")
	os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "out"))
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func get(h http.Handler, method, target, host string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader("body"))
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestListingEscapes(t *testing.T) {
	w := get(Handler(tree(t), addr, false), "GET", "/", addr)
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("Content-Security-Policy") != listCSP {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	if strings.Contains(body, "<script>") || strings.Contains(body, "<img") {
		t.Fatalf("name not escaped:\n%s", body)
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;script&gt;.html", "&#34;&gt;&lt;img src=x onerror=alert(1)&gt;.html",
		`href="./%3Cscript%3Ealert%281%29%3Cscript%3E.html"`} {
		if !strings.Contains(body, want) {
			t.Errorf("listing lacks %s:\n%s", want, body)
		}
	}
	if !strings.Contains(body, `href="./javascript:alert%281%29"`) && !strings.Contains(body, `href="./javascript:alert(1)"`) {
		t.Fatalf("scheme-looking name is not a relative path:\n%s", body)
	}
	if strings.Contains(body, ".env") || strings.Contains(body, ".git") || !strings.Contains(body, ".well-known/") {
		t.Errorf("dotfiles: want .env and .git hidden, .well-known shown:\n%s", body)
	}
}

func TestServe(t *testing.T) {
	h := Handler(tree(t), addr, false)
	cases := []struct {
		method, target, host string
		code                 int
		ctype, body          string
	}{
		{"GET", "/site/", addr, 200, "text/html; charset=utf-8", "<h1>site</h1>"},
		{"GET", "/site", addr, 301, "", ""},
		{"GET", "/site/app.js", addr, 200, "text/javascript; charset=utf-8", "console.log(1)"},
		{"HEAD", "/site/app.js", addr, 200, "text/javascript; charset=utf-8", ""},
		{"GET", "/docs/a%20b.md", addr, 200, "text/markdown; charset=utf-8", "# a"},
		{"GET", "/docs/", addr, 200, "text/html; charset=utf-8", "a b.md"},
		{"GET", "/nope", addr, 404, "", ""},
		{"GET", "/.env", addr, 404, "", ""},
		{"GET", "/.git/config", addr, 404, "", ""},
		{"GET", "/.well-known/security.txt", addr, 200, "text/plain; charset=utf-8", "Contact: x"},
		{"GET", "/out/secret", addr, 403, "", ""},
		{"GET", "/site/", "evil.example:8080", 403, "", ""}, // DNS rebinding on loopback
		{"PUT", "/site/app.js", addr, 405, "", ""},
		{"POST", "/site/", addr, 405, "", ""},
		{"DELETE", "/site/app.js", addr, 405, "", ""},
		{"OPTIONS", "/", addr, 405, "", ""},
	}
	for _, c := range cases {
		w := get(h, c.method, c.target, c.host)
		if w.Code != c.code || (c.ctype != "" && w.Header().Get("Content-Type") != c.ctype) ||
			(c.body != "" && !strings.Contains(w.Body.String(), c.body)) {
			t.Errorf("%s %s (Host %s): %d %q %q", c.method, c.target, c.host, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
		if c.code == 200 && w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", c.target)
		}
	}
}

func TestSPA(t *testing.T) {
	r := tree(t)
	if w := get(Handler(r, addr, true), "GET", "/no/such/route", addr); w.Code != 404 {
		t.Errorf("-spa without an index.html at the root: %d, want 404", w.Code)
	}
	appRoot, err := root.Open(filepath.Join(rootDir(t, r), "app"))
	if err != nil {
		t.Fatal(err)
	}
	defer appRoot.Close()
	spa := Handler(appRoot, addr, true)
	for _, p := range []string{"/", "/no/such/route", "/users/42"} {
		if w := get(spa, "GET", p, addr); w.Code != 200 || !strings.Contains(w.Body.String(), "<p>spa</p>") {
			t.Errorf("-spa %s: %d %q", p, w.Code, w.Body)
		}
	}
	if w := get(Handler(appRoot, addr, false), "GET", "/users/42", addr); w.Code != 404 {
		t.Errorf("without -spa: %d", w.Code)
	}
}

// rootDir recovers the tree's host path from the listing test's fixture.
func rootDir(t *testing.T, r *root.Root) string {
	f, err := r.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return f.Name()
}

func TestHostCheckOnlyOnLoopback(t *testing.T) {
	r := tree(t)
	if w := get(Handler(r, "0.0.0.0:8080", false), "GET", "/site/", "192.168.1.5:8080"); w.Code != 200 {
		t.Errorf("LAN address with a LAN Host: %d", w.Code)
	}
	for a, want := range map[string]bool{"127.0.0.1:8080": true, "[::1]:80": true, "localhost:1": true,
		":8080": false, "0.0.0.0:80": false, "192.168.1.5:80": false, "bad": false} {
		if Loopback(a) != want {
			t.Errorf("Loopback(%q) != %v", a, want)
		}
	}
}
