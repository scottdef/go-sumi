package charts

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// The vendored file is the one assets/README.md names.
func TestVendored(t *testing.T) {
	sum := sha256.Sum256([]byte(script))
	if got := hex.EncodeToString(sum[:]); got != SHA256 {
		t.Fatalf("echarts.min.js sha256 %s: update assets/README.md and this test together", got)
	}
	for _, f := range []string{"assets/NOTICE", "assets/LICENSE"} {
		if b, err := notices.ReadFile(f); err != nil || !strings.Contains(string(b), "Apache") {
			t.Errorf("%s missing or not Apache's: %v", f, err)
		}
	}
}

func TestSource(t *testing.T) {
	if Source() != script || !strings.Contains(Notice(), "Apache ECharts") {
		t.Errorf("Source or Notice: %q", Notice())
	}
}

func TestAsset(t *testing.T) {
	w := httptest.NewRecorder()
	Asset().ServeHTTP(w, httptest.NewRequest("GET", Script, nil))
	if w.Code != 200 || w.Body.Len() != len(script) || w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("%d, %d bytes, %q", w.Code, w.Body.Len(), w.Header().Get("Content-Type"))
	}
	r := httptest.NewRequest("GET", Script, nil)
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	w = httptest.NewRecorder()
	Asset().ServeHTTP(w, r)
	if w.Code != 304 {
		t.Errorf("revalidation: %d", w.Code)
	}
}

func TestPage(t *testing.T) {
	c := Line("", "t <b>", "line one\nline two", "s", "Mbit/s", Series{"a", []float64{1, 2, 3}, []float64{4, 5, 6}})
	w := httptest.NewRecorder()
	if err := Write(w, c); err != nil {
		t.Fatal(err)
	}
	page := w.Body.String()
	if !strings.Contains(string(Snippet(Line("live", "t", "", "s", "y"))), `id="live"`) {
		t.Errorf("snippet lacks its id")
	}
	// Every external reference is the embedded script, at this origin.
	srcs := regexp.MustCompile(`(?:src|href)="([^"]*)"`).FindAllStringSubmatch(page, -1)
	if len(srcs) != 1 || srcs[0][1] != Script {
		t.Fatalf("references %v, want just %s", srcs, Script)
	}
	if strings.Contains(page, "go-echarts.github.io") || strings.Contains(page, "<title>t <b>") {
		t.Errorf("CDN or unescaped title in page:\n%s", page)
	}
	if !strings.Contains(page, "[1,4]") || !strings.Contains(page, `"step":"end"`) {
		t.Errorf("data or options missing:\n%s", page)
	}
	// The CSP names exactly the page's inline script by hash, and no 'unsafe-inline' for scripts.
	csp := w.Header().Get("Content-Security-Policy")
	m := inline.FindAllStringSubmatch(page, -1)
	if len(m) != 1 {
		t.Fatalf("%d inline scripts", len(m))
	}
	sum := sha256.Sum256([]byte(m[0][1]))
	want := "script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';"
	if !strings.Contains(csp, want) || strings.Contains(strings.SplitN(csp, "style-src", 2)[0], "'unsafe-") {
		t.Errorf("CSP %q, want %q", csp, want)
	}
	for _, d := range []string{"default-src 'none'", "frame-ancestors 'self'", "base-uri 'none'"} {
		if !strings.Contains(csp, d) {
			t.Errorf("CSP lacks %s", d)
		}
	}
}
