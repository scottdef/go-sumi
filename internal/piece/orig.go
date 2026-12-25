package piece

import (
	"bytes"
	"fmt"
	"os"
)

// Bytes is an Original held in memory, for new files and tests.
func Bytes(b []byte) Original { return memory{bytes.NewReader(b)} }

type memory struct{ *bytes.Reader }

func (m memory) Len() int64   { return m.Size() }
func (m memory) Close() error { return nil }

// file reads the original through its open file, for systems where
// mapping it would need unsafe (Windows, Plan 9) and for files too big to
// map. The length is fixed when it opens; a file that shrinks later reads
// short, and the buffer reports ErrChanged.
type file struct {
	f    *os.File
	size int64
}

func openFile(f *os.File) (Original, error) {
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("piece: %w", err)
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("piece: %s is not a regular file", fi.Name())
	}
	return &file{f, fi.Size()}, nil
}

func (o *file) ReadAt(p []byte, off int64) (int, error) { return o.f.ReadAt(p, off) }
func (o *file) Len() int64                              { return o.size }
func (o *file) Close() error                            { return o.f.Close() }
