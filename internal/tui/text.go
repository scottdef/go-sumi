package tui

import (
	"bytes"
	"io"
	"unicode/utf8"
)

// The editor never holds the text as lines: these walk the buffer through
// io.ReaderAt, a chunk at a time, so a cursor move costs the line it
// crosses, not the file.

const (
	scanChunk = 4096
	tabWidth  = 4
)

type text interface {
	io.ReaderAt
	Len() int64
}

// lineStart is the offset of the start of the line holding off.
func lineStart(t text, off int64) int64 {
	var buf [scanChunk]byte
	for end := off; end > 0; {
		start := max(end-scanChunk, 0)
		n, _ := t.ReadAt(buf[:end-start], start)
		if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
			return start + int64(i) + 1
		}
		end = start
	}
	return 0
}

// lineEnd is the offset of the newline ending the line holding off, or
// the text's length on the last line.
func lineEnd(t text, off int64) int64 {
	var buf [scanChunk]byte
	size := t.Len()
	for p := off; p < size; {
		n, _ := t.ReadAt(buf[:min(scanChunk, size-p)], p)
		if n == 0 {
			break
		}
		if i := bytes.IndexByte(buf[:n], '\n'); i >= 0 {
			return p + int64(i)
		}
		p += int64(n)
	}
	return size
}

// countLines is the number of newlines in [a, b).
func countLines(t text, a, b int64) int {
	var buf [scanChunk]byte
	n := 0
	for p := a; p < b; {
		m, _ := t.ReadAt(buf[:min(scanChunk, b-p)], p)
		if m == 0 {
			break
		}
		n += bytes.Count(buf[:m], []byte{'\n'})
		p += int64(m)
	}
	return n
}

// prevRune is the offset of the rune before off.
func prevRune(t text, off int64) int64 {
	if off <= 0 {
		return 0
	}
	var buf [utf8.UTFMax]byte
	start := max(off-utf8.UTFMax, 0)
	n, _ := t.ReadAt(buf[:off-start], start)
	_, size := utf8.DecodeLastRune(buf[:n])
	return off - int64(max(size, 1))
}

// nextRune is the offset of the rune after off.
func nextRune(t text, off int64) int64 {
	if off >= t.Len() {
		return t.Len()
	}
	var buf [utf8.UTFMax]byte
	n, _ := t.ReadAt(buf[:min(utf8.UTFMax, t.Len()-off)], off)
	_, size := utf8.DecodeRune(buf[:n])
	return off + int64(max(size, 1))
}

// cellWidth is how wide r draws at column col.
func cellWidth(r rune, col int) int {
	if r == '\t' {
		return tabWidth - col%tabWidth
	}
	return runeWidth(printable(r))
}

// walk calls f for each rune of [from, to) with its offset and column,
// until f returns false.
func walk(t text, from, to int64, f func(off int64, r rune, col int) bool) {
	var buf [scanChunk + utf8.UTFMax]byte
	col, keep := 0, 0
	for p := from; p < to; {
		n, _ := t.ReadAt(buf[keep:keep+int(min(scanChunk, to-p))], p)
		if n == 0 {
			return
		}
		b := buf[:keep+n]
		base := p - int64(keep)
		i := 0
		for i < len(b) {
			if !utf8.FullRune(b[i:]) && p+int64(n) < to {
				break // the rest of this rune is in the next chunk
			}
			r, size := utf8.DecodeRune(b[i:])
			if !f(base+int64(i), r, col) {
				return
			}
			col += cellWidth(r, col)
			i += size
		}
		keep = copy(buf[:], b[i:])
		p += int64(n)
	}
}

// colOf is the display column of off on the line starting at ls.
func colOf(t text, ls, off int64) int {
	col := 0
	walk(t, ls, off, func(_ int64, r rune, c int) bool {
		col = c + cellWidth(r, c)
		return true
	})
	return col
}

// offAt is the offset on the line [ls, le) nearest display column col,
// never past it.
func offAt(t text, ls, le int64, col int) int64 {
	at := le
	walk(t, ls, le, func(off int64, r rune, c int) bool {
		if c+cellWidth(r, c) > col {
			at = off
			return false
		}
		return true
	})
	return at
}
