package piece

import (
	"bytes"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"sumi/internal/budget"
	"sumi/internal/root"
)

func tree(t *testing.T, files map[string][]byte) *root.Root {
	t.Helper()
	dir := t.TempDir()
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestOpenEditSave(t *testing.T) {
	r := tree(t, map[string][]byte{"a.txt": []byte("line one\nline two\n"), "empty": nil})
	b, err := Open(r, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if got := content(t, b); got != "line one\nline two\n" {
		t.Fatalf("got %q", got)
	}
	b.Insert(9, []byte("line 1.5\n"))
	// Save the way the UI does: a temp file renamed over the original.
	// The mapping keeps the old inode, so the buffer stays intact.
	if err := r.WriteFrom("a.txt", io.NewSectionReader(b, 0, b.Len()), b.Len(), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := content(t, b); got != "line one\nline 1.5\nline two\n" {
		t.Fatalf("after save, buffer %q", got)
	}
	f, _ := r.Open("a.txt")
	disk, _ := io.ReadAll(f)
	f.Close()
	if string(disk) != "line one\nline 1.5\nline two\n" {
		t.Fatalf("on disk %q", disk)
	}

	e, err := Open(r, "empty")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.Insert(0, []byte("new"))
	if got := content(t, e); got != "new" {
		t.Fatalf("empty file: %q", got)
	}
	if _, err := Open(r, "../escape"); err == nil {
		t.Fatal("Open outside the tree succeeded")
	}
}

// Another program truncating a mapped file must give an error, not a
// SIGBUS that kills sumi.
func TestTruncatedUnderneath(t *testing.T) {
	if !mapped {
		t.Skip("no mmap here")
	}
	big := bytes.Repeat([]byte("x"), 1<<20)
	r := tree(t, map[string][]byte{"big": big})
	b, err := Open(r, "big")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := os.Truncate(filepath.Join(r.Dir(), "big"), 0); err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 16)
	if _, err := b.ReadAt(p, 1<<19); err != ErrChanged {
		t.Fatalf("ReadAt after truncation = %v, want ErrChanged", err)
	}
	if _, err := b.WriteTo(io.Discard); err != ErrChanged {
		t.Fatalf("WriteTo after truncation = %v, want ErrChanged", err)
	}
}

// Streaming a large mapped file out (a save) must not leave it all
// resident: PLAN's peak-RSS gate counts file-backed pages too.
func TestSaveKeepsRSSFlat(t *testing.T) {
	if runtime.GOOS != "linux" || testing.Short() {
		t.Skip("RSS is measured on Linux")
	}
	const size = 64 << 20
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "big"))
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("0123456789abcdef"), 4096)
	h := sha256.New()
	for n := 0; n < size; n += len(chunk) {
		f.Write(chunk)
		h.Write(chunk)
	}
	f.Close()
	want := h.Sum(nil)
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := Open(r, "big")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.Insert(size/2, []byte("middle"))
	b.Delete(size/2, 6)
	before := rssKiB()
	h.Reset()
	if _, err := b.WriteTo(h); err != nil {
		t.Fatal(err)
	}
	grew := rssKiB() - before
	if !bytes.Equal(h.Sum(nil), want) {
		t.Fatal("streamed content differs")
	}
	t.Logf("streamed %d MiB, RSS grew %d KiB (peak so far %d KiB)", size>>20, grew, budget.PeakKiB())
	if grew > 8<<10 {
		t.Fatalf("RSS grew %d KiB streaming a %d MiB mapped file; want < 8 MiB", grew, size>>20)
	}
}

func rssKiB() int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return -1
	}
	for _, l := range bytes.Split(b, []byte("\n")) {
		if bytes.HasPrefix(l, []byte("VmRSS:")) {
			var n int64
			for _, c := range l {
				if c >= '0' && c <= '9' {
					n = n*10 + int64(c-'0')
				}
			}
			return n
		}
	}
	return -1
}
