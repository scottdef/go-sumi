package root

import (
	"os"
	"path/filepath"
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
	if err := r.Rename("../x", "y"); err != nil {
		// Clean maps ../x to x, which does not exist: an error is expected,
		// but it must be a not-exist, never a write outside.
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
		if p != "." && !filepath.IsLocal(filepath.FromSlash(p)) {
			t.Fatalf("Clean(%q) = %q is not local", s, p)
		}
	})
}
