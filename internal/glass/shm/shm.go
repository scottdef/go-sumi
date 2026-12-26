//go:build linux || freebsd || openbsd || netbsd || dragonfly

package shm

import (
	"fmt"
	"os"
	"syscall"
)

// Mem is shared memory mapped read-write here; File is what to send.
type Mem struct {
	File *os.File
	B    []byte
}

// New makes size bytes of zeroed shared memory with no name in any
// directory.
func New(size int) (*Mem, error) {
	if size <= 0 {
		return nil, fmt.Errorf("shm: size %d", size)
	}
	f, err := anon()
	if err != nil {
		return nil, fmt.Errorf("shm: %w", err)
	}
	if err := f.Truncate(int64(size)); err != nil {
		f.Close()
		return nil, fmt.Errorf("shm: %w", err)
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("shm: mmap: %w", err)
	}
	return &Mem{File: f, B: b}, nil
}

// Close unmaps the memory and closes the file; the other side's mapping
// stays until it lets go.
func (m *Mem) Close() error {
	err := syscall.Munmap(m.B)
	m.B = nil
	if err2 := m.File.Close(); err == nil {
		err = err2
	}
	return err
}

// tempAnon makes a file in the runtime directory, as Wayland clients did
// before memfd, and removes its name at once. The directory comes from
// the session (XDG_RUNTIME_DIR), not from a user's path (CLAUDE.md
// rule 3 is about those).
func tempAnon() (*os.File, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	f, err := os.CreateTemp(dir, "sumi-shm-*")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
