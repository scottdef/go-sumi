package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sumi/internal/guard"
	"sumi/internal/root"
)

const addr, cookie, token = "127.0.0.1:4242", "sumi_4242", "tok"

type fixture struct {
	t       *testing.T
	dir     string // the tree
	outside string // must never change
	a       *API
	h       http.Handler
}

func setup(t *testing.T) *fixture {
	f := &fixture{t: t, dir: t.TempDir(), outside: t.TempDir()}
	os.WriteFile(filepath.Join(f.outside, "secret"), []byte("s"), 0o600)
	os.WriteFile(filepath.Join(f.dir, "a.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(f.dir, "has space.md"), []byte("# x\n"), 0o644)
	os.Mkdir(filepath.Join(f.dir, "sub"), 0o755)
	if err := os.Symlink(f.outside, filepath.Join(f.dir, "out")); err != nil {
		t.Skip(err)
	}
	r, err := root.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	f.a = &API{Root: r, now: func() time.Time { return time.Unix(0, 42) }}
	f.h = guard.Wrap(f.a.Handler(), addr, cookie, token)
	return f
}

// do sends one guarded request. hdr pairs are header name, value.
func (f *fixture) do(method, target, body string, hdr ...string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, rd)
	r.Host = addr
	r.AddCookie(&http.Cookie{Name: cookie, Value: token})
	if method != "GET" && method != "HEAD" {
		r.Header.Set("X-Sumi", "1")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i+1] == "" {
			r.Header.Del(hdr[i])
		} else {
			r.Header.Set(hdr[i], hdr[i+1])
		}
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func form(kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

const ctForm = "application/x-www-form-urlencoded"

func (f *fixture) etag(p string) string {
	fi, err := os.Stat(filepath.Join(f.dir, p))
	if err != nil {
		f.t.Fatal(err)
	}
	return ETag(fi)
}

func (f *fixture) outsideUntouched() {
	f.t.Helper()
	es, _ := os.ReadDir(f.outside)
	if len(es) != 1 || es[0].Name() != "secret" {
		f.t.Fatalf("something was written outside the tree: %v", es)
	}
	if es, _ := os.ReadDir(filepath.Dir(f.dir)); len(es) > 0 {
		for _, e := range es {
			if e.Name() == "x" || e.Name() == "pwn" {
				f.t.Fatalf("escaped to parent: %s", e.Name())
			}
		}
	}
}

func TestStatusCodes(t *testing.T) {
	f := setup(t)
	et := f.etag("a.txt")
	cases := []struct {
		name, method, target, body string
		hdr                        []string
		want                       int
	}{
		{"ls root", "GET", "/api/ls?p=.", "", nil, 200},
		{"ls empty p", "GET", "/api/ls", "", nil, 200},
		{"ls missing", "GET", "/api/ls?p=nope", "", nil, 404},
		{"ls a file", "GET", "/api/ls?p=a.txt", "", nil, 400},
		{"ls dotdot", "GET", "/api/ls?p=../", "", nil, 400},
		{"ls absolute", "GET", "/api/ls?p=/etc", "", nil, 400},
		{"ls backslash", "GET", `/api/ls?p=a\b`, "", nil, 400},
		{"ls escaping symlink", "GET", "/api/ls?p=out", "", nil, 403},
		{"get", "GET", "/f/a.txt", "", nil, 200},
		{"head", "HEAD", "/f/a.txt", "", nil, 200},
		{"get 304", "GET", "/f/a.txt", "", []string{"If-None-Match", et}, 304},
		{"get range", "GET", "/f/a.txt", "", []string{"Range", "bytes=1-2"}, 206},
		{"get missing", "GET", "/f/nope", "", nil, 404},
		{"get dir", "GET", "/f/sub", "", nil, 400},
		{"get through escaping symlink", "GET", "/f/out/secret", "", nil, 403},
		{"get encoded dotdot", "GET", "/f/%2e%2e/x", "", nil, 400},
		{"put without If-Match", "PUT", "/f/a.txt", "x", nil, 428},
		{"put stale", "PUT", "/f/a.txt", "x", []string{"If-Match", `"1-1"`}, 412},
		{"put create over existing", "PUT", "/f/a.txt", "x", []string{"If-None-Match", "*"}, 412},
		{"put If-Match on missing", "PUT", "/f/new.txt", "x", []string{"If-Match", `"1-1"`}, 412},
		{"put too large", "PUT", "/f/big", strings.Repeat("x", 64), []string{"If-None-Match", "*"}, 0}, // set below
		{"put through escaping symlink", "PUT", "/f/out/pwn", "x", []string{"If-None-Match", "*"}, 403},
		{"put into missing dir", "PUT", "/f/nodir/x", "x", []string{"If-None-Match", "*"}, 404},
		{"put over dir", "PUT", "/f/sub", "x", []string{"If-Match", "*"}, 409},
		{"put into trash", "PUT", "/f/.sumi-trash/x", "x", []string{"If-None-Match", "*"}, 403},
		{"put without X-Sumi", "PUT", "/f/a.txt", "x", []string{"If-Match", et, "X-Sumi", ""}, 403},
		{"mv missing fields", "POST", "/api/mv", form("from", "a.txt"), []string{"Content-Type", ctForm}, 400},
		{"mv onto existing", "POST", "/api/mv", form("from", "a.txt", "to", "has space.md"), []string{"Content-Type", ctForm}, 409},
		{"mv missing source", "POST", "/api/mv", form("from", "nope", "to", "b"), []string{"Content-Type", ctForm}, 404},
		{"mv out of the tree", "POST", "/api/mv", form("from", "a.txt", "to", "../x"), []string{"Content-Type", ctForm}, 400},
		{"mv absolute", "POST", "/api/mv", form("from", "a.txt", "to", "/tmp/x"), []string{"Content-Type", ctForm}, 400},
		{"mv into escaping symlink", "POST", "/api/mv", form("from", "a.txt", "to", "out/pwn"), []string{"Content-Type", ctForm}, 403},
		{"mv root", "POST", "/api/mv", form("from", ".", "to", "y"), []string{"Content-Type", ctForm}, 400},
		{"mkdir", "POST", "/api/mkdir", form("p", "new/deep"), []string{"Content-Type", ctForm}, 201},
		{"mkdir empty", "POST", "/api/mkdir", form("p", ""), []string{"Content-Type", ctForm}, 400},
		{"mkdir through escaping symlink", "POST", "/api/mkdir", form("p", "out/x"), []string{"Content-Type", ctForm}, 403},
		{"mkdir dotdot", "POST", "/api/mkdir", form("p", "../x"), []string{"Content-Type", ctForm}, 400},
		{"trash root", "POST", "/api/trash", form("p", "."), []string{"Content-Type", ctForm}, 400},
		{"trash missing", "POST", "/api/trash", form("p", "nope"), []string{"Content-Type", ctForm}, 404},
		{"trash the trash", "POST", "/api/trash", form("p", ".sumi-trash"), []string{"Content-Type", ctForm}, 400},
		{"trash dotdot", "POST", "/api/trash", form("p", "../x"), []string{"Content-Type", ctForm}, 400},
		{"preflight", "OPTIONS", "/f/a.txt", "", []string{"X-Sumi", ""}, 403}, // a real preflight never carries X-Sumi
	}
	f.a.MaxBody = 32
	for _, c := range cases {
		if c.name == "put too large" {
			c.want = 413
		}
		if w := f.do(c.method, c.target, c.body, c.hdr...); w.Code != c.want {
			t.Errorf("%s: %d %q, want %d", c.name, w.Code, strings.TrimSpace(w.Body.String()), c.want)
		}
	}
	f.outsideUntouched()
	if _, err := os.Stat(filepath.Join(f.dir, "big")); err == nil {
		t.Error("413 left a file behind")
	}
}

func TestSaveFlow(t *testing.T) {
	f := setup(t)
	et := f.etag("a.txt")
	w := f.do("PUT", "/f/a.txt", "hello, world", "If-Match", et)
	if w.Code != 204 || w.Header().Get("ETag") == et || w.Header().Get("ETag") != f.etag("a.txt") {
		t.Fatalf("save: %d etag %q (was %q)", w.Code, w.Header().Get("ETag"), et)
	}
	if w := f.do("PUT", "/f/a.txt", "lost update", "If-Match", et); w.Code != 412 || w.Header().Get("ETag") != f.etag("a.txt") {
		t.Fatalf("stale save: %d, ETag %q", w.Code, w.Header().Get("ETag"))
	}
	b, _ := os.ReadFile(filepath.Join(f.dir, "a.txt"))
	if string(b) != "hello, world" {
		t.Fatalf("content %q", b)
	}
	if fi, _ := os.Stat(filepath.Join(f.dir, "a.txt")); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode())
	}
	if w := f.do("PUT", "/f/sub/new.md", "# new", "If-None-Match", "*"); w.Code != 201 || w.Header().Get("ETag") == "" {
		t.Fatalf("create: %d", w.Code)
	}
	// GET serves what was saved, with the same ETag and a mimetab type.
	w = f.do("GET", "/f/sub/new.md", "")
	if w.Body.String() != "# new" || w.Header().Get("ETag") != f.etag("sub/new.md") ||
		w.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("get: %q %v", w.Body, w.Header())
	}
	// no temp file left beside the target
	es, _ := os.ReadDir(filepath.Join(f.dir, "sub"))
	if len(es) != 1 {
		t.Fatalf("sub holds %v", es)
	}
}

func TestLs(t *testing.T) {
	f := setup(t)
	os.WriteFile(filepath.Join(f.dir, "tab\tname"), nil, 0o644)
	os.WriteFile(filepath.Join(f.dir, `"quoted`), nil, 0o644)
	w := f.do("GET", "/api/ls?p=.", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	lines := strings.Split(strings.TrimSuffix(w.Body.String(), "\n"), "\n")
	got := map[string]string{} // name → type
	for _, ln := range lines {
		fld := strings.SplitN(ln, " ", 4)
		if len(fld) != 4 {
			t.Fatalf("bad line %q", ln)
		}
		got[fld[3]] = fld[0]
	}
	want := map[string]string{
		`"\"quoted"`: "f", `"has space.md"`: "f", `"tab\tname"`: "f",
		"a.txt": "f", "out": "l", "sub": "d",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for n, ty := range want {
		if got[n] != ty {
			t.Errorf("%s: type %q, want %q (listing %q)", n, got[n], ty, w.Body)
		}
	}
	if !strings.Contains(w.Body.String(), "f 5 ") { // a.txt is 5 bytes
		t.Errorf("size missing: %q", w.Body)
	}

	w = f.do("GET", "/api/ls?p=.&json=1", "")
	var es []entry
	if err := json.Unmarshal(w.Body.Bytes(), &es); err != nil || len(es) != 6 {
		t.Fatalf("json: %v %s", err, w.Body)
	}
	for _, e := range es {
		if e.Name == "has space.md" && (e.Type != "f" || e.Size != 4 || e.Mtime == 0) {
			t.Errorf("json entry %+v", e)
		}
	}
}

func TestMvMkdirTrash(t *testing.T) {
	f := setup(t)
	ct := []string{"Content-Type", ctForm}
	if w := f.do("POST", "/api/mv", form("from", "a.txt", "to", "sub/b.txt"), ct...); w.Code != 204 {
		t.Fatalf("mv: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "sub/b.txt")); err != nil {
		t.Fatal(err)
	}
	w := f.do("POST", "/api/trash", form("p", "sub/b.txt"), ct...)
	if w.Code != 200 || w.Body.String() != ".sumi-trash/42-b.txt\n" {
		t.Fatalf("trash: %d %q", w.Code, w.Body)
	}
	if b, err := os.ReadFile(filepath.Join(f.dir, ".sumi-trash/42-b.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("trashed file: %q %v", b, err)
	}
	if w := f.do("POST", "/api/trash", form("p", "sub"), ct...); w.Code != 200 {
		t.Fatalf("trash dir: %d", w.Code)
	}
	if w := f.do("POST", "/api/mkdir", form("p", "x/y/z"), ct...); w.Code != 201 {
		t.Fatalf("mkdir: %d", w.Code)
	}
	if fi, err := os.Stat(filepath.Join(f.dir, "x/y/z")); err != nil || !fi.IsDir() {
		t.Fatal("mkdir did not create")
	}
	f.outsideUntouched()
}

func TestReadOnly(t *testing.T) {
	f := setup(t)
	f.a.RO = true
	ct := []string{"Content-Type", ctForm}
	for _, c := range []struct{ method, target, body string }{
		{"PUT", "/f/a.txt", "x"},
		{"POST", "/api/mv", form("from", "a.txt", "to", "b")},
		{"POST", "/api/mkdir", form("p", "d")},
		{"POST", "/api/trash", form("p", "a.txt")},
	} {
		if w := f.do(c.method, c.target, c.body, append(ct, "If-Match", f.etag("a.txt"))...); w.Code != 403 {
			t.Errorf("-ro %s %s: %d", c.method, c.target, w.Code)
		}
	}
	if w := f.do("GET", "/f/a.txt", ""); w.Code != 200 {
		t.Errorf("-ro read: %d", w.Code)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "a.txt")); string(b) != "hello" {
		t.Error("-ro wrote")
	}
}

func TestHex(t *testing.T) {
	f := setup(t)
	big := make([]byte, HexMax+100)
	for i := range big {
		big[i] = byte(i)
	}
	os.WriteFile(filepath.Join(f.dir, "blob.bin"), big, 0o644)
	w := f.do("GET", "/api/hex?p=blob.bin", "")
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "00000000  00 01 02 03 04 05 06 07  08 09 0a 0b 0c 0d 0e 0f  |................|\n") {
		t.Fatalf("%d %q", w.Code, w.Body.String()[:min(80, w.Body.Len())])
	}
	if n := strings.Count(w.Body.String(), "\n"); n != HexMax/16 {
		t.Errorf("%d lines, want %d (first 64 KiB only)", n, HexMax/16)
	}
	for _, c := range []struct {
		p    string
		want int
	}{{"nope", 404}, {"sub", 400}, {"out/secret", 403}, {"../x", 400}} {
		if w := f.do("GET", "/api/hex?p="+c.p, ""); w.Code != c.want {
			t.Errorf("hex %s: %d, want %d", c.p, w.Code, c.want)
		}
	}
}
