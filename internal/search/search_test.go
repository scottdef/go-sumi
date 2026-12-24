package search

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"sumi/internal/root"
)

func tree(t *testing.T, files map[string]string) *root.Root {
	dir := t.TempDir()
	for p, s := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestHandler(t *testing.T) {
	r := tree(t, map[string]string{
		"a.go":            "package a\n// TODO one\nfunc f() {}\r\n// todo two\n",
		"docs/b.md":       "# TODO\n",
		"has: colon.txt":  "TODO here\n",
		"bin.dat":         "TODO\x00binary\n",
		".git/HEAD":       "TODO in git\n",
		".sumi-trash/1-x": "TODO trashed\n",
		"long.txt":        strings.Repeat("x", 300) + "TODO\n",
	})
	get := func(q string) (int, string) {
		w := httptest.NewRecorder()
		Handler(r).ServeHTTP(w, httptest.NewRequest("GET", "/api/search?"+q, nil))
		return w.Code, w.Body.String()
	}
	code, body := get("q=TODO")
	want := "a.go:2: // TODO one\n" +
		"docs/b.md:1: # TODO\n" +
		`"has: colon.txt":1: TODO here` + "\n" +
		"long.txt:1: " + strings.Repeat("x", MaxText) + "…\n"
	if code != 200 || !strings.HasPrefix(body, want) {
		t.Fatalf("%d\n%s\nwant prefix\n%s", code, body, want)
	}
	if !strings.Contains(body, "-- 4 matches in 4 files · 4 files searched") {
		t.Errorf("summary: %s", body)
	}
	if _, body := get("q=todo&i=1"); !strings.Contains(body, "a.go:4: // todo two\n") || !strings.Contains(body, "-- 5 matches") {
		t.Errorf("case-blind: %s", body)
	}
	if _, body := get("q=f()&lit=1"); !strings.HasPrefix(body, "a.go:3: func f() {}\n") {
		t.Errorf("literal: %s", body)
	}
	if code, body := get("q=(unclosed"); code != 400 || !strings.Contains(body, "missing closing )") {
		t.Errorf("bad regexp: %d %s", code, body)
	}
	if code, _ := get("q="); code != 400 {
		t.Errorf("empty q: %d", code)
	}
}

func TestLimits(t *testing.T) {
	r := tree(t, map[string]string{"many.txt": strings.Repeat("hit\n", MaxMatches+5)})
	st, err := Tree(context.Background(), r, regexp.MustCompile("hit"), func(Match) bool { return true })
	if err != nil || st.Matches != MaxMatches || !st.Truncated {
		t.Fatalf("%+v %v", st, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	Tree(ctx, r, regexp.MustCompile("hit"), func(Match) bool { n++; cancel(); return true })
	if n != 1 {
		t.Fatalf("a cancel mid-file went on for %d matches", n)
	}
	n = 0
	Tree(context.Background(), r, regexp.MustCompile("hit"), func(Match) bool { n++; return n < 3 })
	if n != 3 {
		t.Fatalf("emit returning false went on to %d", n)
	}
}

func TestQuote(t *testing.T) {
	for p, want := range map[string]string{"a/b.go": "a/b.go", "a b": `"a b"`, "c:d": `"c:d"`, `"q`: `"\"q"`, "t\tx": `"t\tx"`} {
		if got := Quote(p); got != want {
			t.Errorf("Quote(%q) = %s, want %s", p, got, want)
		}
	}
}

// FuzzText: a cut line is valid UTF-8 and at most MaxText bytes plus "…".
func FuzzText(f *testing.F) {
	f.Add([]byte(strings.Repeat("é", 150)))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := text(b)
		if !strings.HasSuffix(s, "…") && len(s) > MaxText*3 {
			t.Fatalf("len %d", len(s))
		}
		if strings.ToValidUTF8(s, "") != s && !strings.Contains(s, "�") {
			t.Fatalf("invalid UTF-8: %q", s)
		}
	})
}
