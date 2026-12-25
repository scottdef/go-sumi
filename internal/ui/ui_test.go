package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PLAN §5.3: plain JS under 600 lines, about 40 KiB of UI in all.
func TestBudget(t *testing.T) {
	js := assets["sumi.js"].body
	if n := bytes.Count(js, []byte("\n")); n > 600 {
		t.Errorf("sumi.js is %d lines, budget 600", n)
	}
	total := 0
	for name, a := range assets {
		total += len(a.body)
		t.Logf("%-10s %6d bytes", name, len(a.body))
	}
	if total > 40<<10 {
		t.Errorf("assets total %d bytes, budget %d", total, 40<<10)
	}
	t.Logf("total      %6d bytes", total)
}

func TestHandler(t *testing.T) {
	h := Handler("http://127.0.0.1:5001")
	cases := []struct {
		method, path string
		code         int
		ctype        string
	}{
		{"GET", "/", 200, "text/html; charset=utf-8"},
		{"HEAD", "/", 200, "text/html; charset=utf-8"},
		{"GET", "/sumi.js", 200, "text/javascript; charset=utf-8"},
		{"GET", "/sumi.css", 200, "text/css; charset=utf-8"},
		{"GET", "/index.html", 404, ""},
		{"GET", "/nope", 404, ""},
		{"POST", "/", 405, ""},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.code || (c.ctype != "" && w.Header().Get("Content-Type") != c.ctype) {
			t.Errorf("%s %s: %d %q", c.method, c.path, w.Code, w.Header().Get("Content-Type"))
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Header().Get("Content-Security-Policy") != CSP("http://127.0.0.1:5001") ||
		!strings.HasSuffix(w.Header().Get("Content-Security-Policy"), "; frame-src 'self' http://127.0.0.1:5001") || !strings.Contains(w.Body.String(), `id="tree"`) ||
		!strings.Contains(w.Body.String(), `id="preview"`) {
		t.Errorf("index: %v", w.Header())
	}
	r := httptest.NewRequest("GET", "/sumi.js", nil)
	r.Header.Set("If-None-Match", assets["sumi.js"].etag)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified {
		t.Errorf("revalidation: %d", w.Code)
	}
}
