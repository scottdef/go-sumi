package root

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEscapes(t *testing.T) {
	outside := t.TempDir()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600)
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.WriteFrom("link/pwn", strings.NewReader("x"), 1, 0o600); err == nil {
		t.Fatal("write through escaping symlink succeeded")
	}
	if err := r.MkdirAll("link/a/b", 0o755); err == nil {
		t.Fatal("mkdir through escaping symlink succeeded")
	}
	if err := r.Rename("../x", "y"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Rename(../x): %v, want fs.ErrInvalid", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn")); err == nil {
		t.Fatal("file escaped the root")
	}
}

func TestWriteRename(t *testing.T) {
	r, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.MkdirAll("a/b/c", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteFrom("a/b/c/x.md", strings.NewReader("# hi\n"), 5, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("a/b/c/x.md", "a/y.md"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "a/y.md"))
	if err != nil || string(b) != "# hi\n" {
		t.Fatalf("got %q, %v", b, err)
	}
}

func FuzzClean(f *testing.F) {
	for _, s := range []string{"", ".", "..", "../../etc/passwd", "a/../../b", "/abs", "a//b/", `a\..\b`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p, err := Clean(s)
		if err != nil {
			return
		}
		if strings.HasPrefix(s, "/") || slices.Contains(strings.Split(s, "/"), "..") {
			t.Fatalf("Clean(%q) = %q, want an error", s, p)
		}
		if p != "." && !filepath.IsLocal(filepath.FromSlash(p)) {
			t.Fatalf("Clean(%q) = %q is not local", s, p)
		}
	})
}

func TestAccessAndIsEscape(t *testing.T) {
	outside := t.TempDir()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Skip(err)
	}
	os.Symlink("a.txt", filepath.Join(dir, "in"))
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if fi, err := r.Stat("in"); err != nil || fi.Size() != 5 {
		t.Fatalf("Stat through an inside symlink: %v %v", fi, err)
	}
	if fi, err := r.Lstat("out"); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("Lstat: %v %v", fi, err)
	}
	for _, p := range []string{"out/secret", "out"} {
		if _, err := r.Open(p); !IsEscape(err) {
			t.Errorf("Open(%q): %v, want an escape", p, err)
		}
	}
	if _, err := r.ReadDir("out"); !IsEscape(err) {
		t.Errorf("ReadDir(out): %v", err)
	}
	if IsEscape(os.ErrNotExist) || IsEscape(nil) {
		t.Error("IsEscape too broad")
	}
	es, err := r.ReadDir(".")
	if err != nil || len(es) != 3 || es[0].Name() != "a.txt" {
		t.Fatalf("ReadDir: %v %v", es, err)
	}
	if err := r.WriteFrom("b.txt", strings.NewReader("streamed"), -1, 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, _ := r.Stat("b.txt"); fi == nil || fi.Size() != 8 {
		t.Fatal("WriteFrom n<0")
	}
}
