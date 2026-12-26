//go:build linux || freebsd || openbsd || netbsd || dragonfly

package shm

import (
	"os"
	"syscall"
	"testing"
)

// TestShared: what is written through one mapping is seen through
// another of the same file, as the compositor would see it.
func TestShared(t *testing.T) {
	m, err := New(1 << 16)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if len(m.B) != 1<<16 || m.B[100] != 0 {
		t.Fatalf("len %d, byte %d", len(m.B), m.B[100])
	}
	other, err := syscall.Mmap(int(m.File.Fd()), 0, 1<<16, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(other)
	m.B[12345] = 0xab
	if other[12345] != 0xab {
		t.Error("the write isn't shared")
	}
	if st, err := m.File.Stat(); err != nil || st.Size() != 1<<16 {
		t.Errorf("stat: %v %v", st, err)
	}
}

func TestTempAnon(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	f, err := tempAnon()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("a name is left: %v", ents)
	}
}

func TestBadSize(t *testing.T) {
	if _, err := New(0); err == nil {
		t.Error("size 0 worked")
	}
}
