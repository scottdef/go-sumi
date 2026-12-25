//go:build !(linux || darwin || freebsd || openbsd || netbsd || dragonfly)

package piece

import "os"

// mapped reports whether this OS maps originals. Windows' MapViewOfFile
// returns an address that only unsafe can turn into a slice, and Plan 9
// has no mmap, so these read the open file instead.
const mapped = false

// Map makes an Original of f, taking ownership of it.
func Map(f *os.File) (Original, error) { return openFile(f) }
