//go:build linux

package watch

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sumi/internal/root"
)

// The real kernel: writes, creates, a new subdirectory, a directory rename,
// deletes, and .git ignored.
func TestInotify(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "docs", "deep"), 0o755))
	must(os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "docs", "deep", "x.md"), nil, 0o644))
	r, err := root.Open(dir)
	must(err)
	defer r.Close()
	var warn bytes.Buffer
	w, err := native(r, &warn)
	must(err)
	defer w.Close()

	expect := func(want string, act func()) {
		t.Helper()
		act()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case got := <-w.Events():
				if got == want {
					return
				}
				if filepath.Base(filepath.Dir(got)) == ".git" || got == ".git" {
					t.Fatalf("event inside .git: %q", got)
				}
			case <-timeout:
				t.Fatalf("no event %q", want)
			}
		}
	}
	expect("docs/deep/x.md", func() { must(os.WriteFile(filepath.Join(dir, "docs", "deep", "x.md"), []byte("hi"), 0o644)) })
	expect("new.md", func() {
		must(os.WriteFile(filepath.Join(dir, ".git", "HEAD"), nil, 0o644))
		must(os.WriteFile(filepath.Join(dir, "new.md"), nil, 0o644))
	})
	expect("sub/inner.md", func() { // the new directory is watched as soon as it appears
		must(os.Mkdir(filepath.Join(dir, "sub"), 0o755))
		must(os.WriteFile(filepath.Join(dir, "sub", "inner.md"), nil, 0o644))
	})
	expect("sub/inner.md", func() { must(os.WriteFile(filepath.Join(dir, "sub", "inner.md"), []byte("again"), 0o644)) })
	expect("moved/deep/x.md", func() { // renamed directories report their new paths
		must(os.Rename(filepath.Join(dir, "docs"), filepath.Join(dir, "moved")))
		must(os.WriteFile(filepath.Join(dir, "moved", "deep", "x.md"), []byte("there"), 0o644))
	})
	expect("new.md", func() { must(os.Remove(filepath.Join(dir, "new.md"))) })
	if warn.Len() != 0 {
		t.Errorf("warnings: %s", warn.String())
	}
	must(w.Close())
	if _, ok := <-w.Events(); ok {
		t.Error("Events not closed")
	}
}

func TestNewUsesInotify(t *testing.T) {
	r, err := root.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w := New(r, os.Stderr)
	defer w.Close()
	if _, ok := w.(*inotify); !ok {
		t.Fatalf("on Linux New should use inotify, got %T", w)
	}
}
