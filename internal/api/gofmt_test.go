package api

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGofmtOnSave(t *testing.T) {
	f := setup(t)
	read := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(f.dir, p))
		return string(b)
	}
	cases := []struct {
		name, path, body, want string
		formatted              bool
	}{
		{"formats Go", "a.go", "package a\nfunc  f( ){x:=1;_=x}\n", "package a\n\nfunc f() { x := 1; _ = x }\n", true},
		{"already formatted", "b.go", "package b\n", "package b\n", false},
		{"does not parse: saved as typed", "c.go", "package c\nfunc {\n", "package c\nfunc {\n", false},
		{"not Go", "d.txt", "package  d\nfunc  f( ){}\n", "package  d\nfunc  f( ){}\n", false},
	}
	for _, c := range cases {
		w := f.do("PUT", "/f/"+c.path, c.body, "If-None-Match", "*")
		if w.Code != 201 {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
		}
		if got := read(c.path); got != c.want {
			t.Errorf("%s: stored %q, want %q", c.name, got, c.want)
		}
		if got := w.Header().Get("X-Sumi-Gofmt") == "1"; got != c.formatted {
			t.Errorf("%s: X-Sumi-Gofmt %v", c.name, got)
		}
		if w.Header().Get("ETag") != f.etag(c.path) {
			t.Errorf("%s: ETag is not the stored file's", c.name)
		}
	}
	// Over MaxGofmt a file is saved byte for byte, both with a known length
	// and chunked (where the first MaxGofmt bytes were already buffered).
	big := "package big\n" + strings.Repeat("var  x=1\n", MaxGofmt/9+10)
	if w := f.do("PUT", "/f/big.go", big, "If-None-Match", "*"); w.Code != 201 || read("big.go") != big {
		t.Fatalf("big Go file: %d, stored %d of %d bytes", w.Code, len(read("big.go")), len(big))
	}
	r, n, formatted, err := gofmt(strings.NewReader(big), -1)
	if err != nil || formatted || n != -1 {
		t.Fatalf("chunked big: n=%d formatted=%v err=%v", n, formatted, err)
	}
	var b strings.Builder
	if _, err := io.Copy(&b, r); err != nil || b.String() != big {
		t.Fatalf("chunked big came back as %d of %d bytes", b.Len(), len(big))
	}
}
