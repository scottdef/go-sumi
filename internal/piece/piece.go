// Package piece is the terminal editor's buffer: a piece table over the
// original file, which is mapped or read in place rather than loaded, with
// undo snapshots.
//
// The original is never copied into the heap. Edits go to an append-only
// add buffer, and the table lists which runs of the original and of the
// add buffer make up the text. Since neither store is ever overwritten, a
// snapshot of the table is a whole version of the text, and undo is
// putting an older table back.
package piece

import (
	"errors"
	"io"
	"slices"

	"sumi/internal/root"
)

// MaxUndo is how many undo groups a buffer keeps; older ones are dropped.
const MaxUndo = 1000

// chunk is how much of the original WriteTo reads at a time.
const chunk = 64 << 10

var (
	// ErrRange is returned for an edit outside the text.
	ErrRange = errors.New("piece: offset out of range")
	// ErrChanged is returned when the mapped original was truncated by
	// another program, so part of it is gone.
	ErrChanged = errors.New("piece: the file changed on disk underneath the buffer")
)

// Original is the unedited file: read in place, never loaded whole.
type Original interface {
	io.ReaderAt
	Len() int64
	Close() error
}

// dropper is an Original that can let go of the memory behind a range it
// has read, so streaming a big file out doesn't leave it all resident.
type dropper interface{ drop(off, n int64) }

// piece is a run of the original (add false) or of the add buffer.
type piece struct {
	add    bool
	off, n int64
}

type snapshot struct {
	pieces []piece
	size   int64
}

// Buffer is editable text. It is not safe for concurrent use.
type Buffer struct {
	orig   Original
	add    []byte
	pieces []piece
	size   int64

	undo, redo []snapshot
	open       bool // the current undo group is still taking edits
}

// New makes a buffer whose text is o. The buffer owns o and closes it.
func New(o Original) *Buffer {
	b := &Buffer{orig: o, size: o.Len()}
	if b.size > 0 {
		b.pieces = []piece{{off: 0, n: b.size}}
	}
	return b
}

// Open opens p in r and makes a buffer over it, mapped where the OS allows.
func Open(r *root.Root, p string) (*Buffer, error) {
	f, err := r.Open(p)
	if err != nil {
		return nil, err
	}
	o, err := Map(f)
	if err != nil {
		return nil, err
	}
	return New(o), nil
}

// Close releases the original.
func (b *Buffer) Close() error { return b.orig.Close() }

// Len is the length of the text.
func (b *Buffer) Len() int64 { return b.size }

// Mark ends the current undo group: the next edit starts a new one, so
// Undo takes back everything since the last Mark at once.
func (b *Buffer) Mark() { b.open = false }

// begin saves the text as it is before the first edit of a group.
func (b *Buffer) begin() {
	if !b.open {
		b.undo = append(b.undo, snapshot{slices.Clone(b.pieces), b.size})
		if len(b.undo) > MaxUndo {
			b.undo = slices.Delete(b.undo, 0, len(b.undo)-MaxUndo)
		}
		b.open = true
	}
	b.redo = nil
}

// Undo puts back the text from before the last undo group and reports
// whether there was one.
func (b *Buffer) Undo() bool {
	b.open = false
	if len(b.undo) == 0 {
		return false
	}
	b.redo = append(b.redo, snapshot{b.pieces, b.size})
	s := b.undo[len(b.undo)-1]
	b.undo = b.undo[:len(b.undo)-1]
	b.pieces, b.size = s.pieces, s.size
	return true
}

// Redo takes back the last Undo and reports whether there was one. Any
// edit after an Undo forgets what Redo could do.
func (b *Buffer) Redo() bool {
	b.open = false
	if len(b.redo) == 0 {
		return false
	}
	b.undo = append(b.undo, snapshot{b.pieces, b.size})
	s := b.redo[len(b.redo)-1]
	b.redo = b.redo[:len(b.redo)-1]
	b.pieces, b.size = s.pieces, s.size
	return true
}

// Insert puts p at off.
func (b *Buffer) Insert(off int64, p []byte) error {
	if off < 0 || off > b.size {
		return ErrRange
	}
	if len(p) == 0 {
		return nil
	}
	wasOpen := b.open
	b.begin()
	n := int64(len(p))
	// Typing: extend the add piece that ends at off, if it also ends the
	// add buffer. Only within an open group, whose table no snapshot
	// shares, so the snapshot's copy of the piece keeps its old length.
	if wasOpen {
		var at int64
		for i := range b.pieces {
			at += b.pieces[i].n
			if at == off && b.pieces[i].add && b.pieces[i].off+b.pieces[i].n == int64(len(b.add)) {
				b.add = append(b.add, p...)
				b.pieces[i].n += n
				b.size += n
				return nil
			}
			if at >= off {
				break
			}
		}
	}
	np := piece{add: true, off: int64(len(b.add)), n: n}
	b.add = append(b.add, p...)
	b.splice(off, 0, &np)
	b.size += n
	return nil
}

// Delete removes n bytes at off.
func (b *Buffer) Delete(off, n int64) error {
	if off < 0 || n < 0 || off+n > b.size || off+n < off {
		return ErrRange
	}
	if n == 0 {
		return nil
	}
	b.begin()
	b.splice(off, n, nil)
	b.size -= n
	return nil
}

// splice replaces [off, off+n) of the text with ins (nil for none). It
// builds a new table, so a snapshot holding the old one is untouched.
func (b *Buffer) splice(off, n int64, ins *piece) {
	end := off + n
	out := make([]piece, 0, len(b.pieces)+2)
	placed := ins == nil
	var at int64
	for _, p := range b.pieces {
		ps, pe := at, at+p.n
		at = pe
		if pe <= off { // wholly before
			out = append(out, p)
			continue
		}
		if ps < off { // the head before off
			out = append(out, piece{p.add, p.off, off - ps})
		}
		if !placed {
			out = append(out, *ins)
			placed = true
		}
		if pe > end { // the tail after end; all of p if it starts there
			cut := max(end, ps) - ps
			out = append(out, piece{p.add, p.off + cut, p.n - cut})
		}
	}
	if !placed { // at the very end, or into an empty buffer
		out = append(out, *ins)
	}
	b.pieces = out
}

// ReadAt reads the text at off, following io.ReaderAt.
func (b *Buffer) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, ErrRange
	}
	var at int64
	n := 0
	for _, pc := range b.pieces {
		if n == len(p) {
			break
		}
		ps, pe := at, at+pc.n
		at = pe
		pos := off + int64(n)
		if pe <= pos {
			continue
		}
		skip := pos - ps
		want := min(int64(len(p)-n), pc.n-skip)
		dst := p[n : n+int(want)]
		if pc.add {
			copy(dst, b.add[pc.off+skip:])
		} else if m, err := b.orig.ReadAt(dst, pc.off+skip); int64(m) < want {
			if err == nil || err == io.EOF {
				err = ErrChanged
			}
			return n + m, err
		}
		n += int(want)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// WriteTo streams the text to w, for saving through root.WriteFrom. Runs
// of the original are read a chunk at a time, and on Linux their pages
// are given back as it goes.
func (b *Buffer) WriteTo(w io.Writer) (int64, error) {
	var total int64
	d, _ := b.orig.(dropper)
	var buf []byte
	for _, pc := range b.pieces {
		if pc.add {
			m, err := w.Write(b.add[pc.off : pc.off+pc.n])
			total += int64(m)
			if err != nil {
				return total, err
			}
			continue
		}
		if buf == nil {
			buf = make([]byte, chunk)
		}
		for off := pc.off; off < pc.off+pc.n; {
			want := min(int64(chunk), pc.off+pc.n-off)
			r, err := b.orig.ReadAt(buf[:want], off)
			if int64(r) < want {
				if err == nil || err == io.EOF {
					err = ErrChanged
				}
				return total, err
			}
			m, err := w.Write(buf[:want])
			total += int64(m)
			if err != nil {
				return total, err
			}
			if d != nil {
				d.drop(off, want)
			}
			off += want
		}
	}
	return total, nil
}
