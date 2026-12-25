package piece

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func content(t testing.TB, b *Buffer) string {
	t.Helper()
	var w strings.Builder
	n, err := b.WriteTo(&w)
	if err != nil || n != b.Len() {
		t.Fatalf("WriteTo = %d, %v; Len %d", n, err, b.Len())
	}
	p := make([]byte, b.Len())
	if m, err := b.ReadAt(p, 0); m != len(p) || (err != nil && err != io.EOF) {
		t.Fatalf("ReadAt all = %d, %v", m, err)
	}
	if string(p) != w.String() {
		t.Fatalf("ReadAt %q != WriteTo %q", p, w.String())
	}
	return w.String()
}

func TestEdits(t *testing.T) {
	b := New(Bytes([]byte("hello world")))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(b.Insert(5, []byte(",")))
	must(b.Insert(b.Len(), []byte("!")))
	must(b.Insert(0, []byte(">> ")))
	if got := content(t, b); got != ">> hello, world!" {
		t.Fatalf("got %q", got)
	}
	must(b.Delete(3, 7)) // "hello, "
	if got := content(t, b); got != ">> world!" {
		t.Fatalf("got %q", got)
	}
	for _, bad := range []func() error{
		func() error { return b.Insert(-1, []byte("x")) },
		func() error { return b.Insert(b.Len()+1, []byte("x")) },
		func() error { return b.Delete(0, b.Len()+1) },
		func() error { return b.Delete(-1, 1) },
		func() error { return b.Delete(1, -1) },
	} {
		if bad() != ErrRange {
			t.Error("out-of-range edit was not refused")
		}
	}
	if got := content(t, b); got != ">> world!" {
		t.Fatalf("a refused edit changed the buffer: %q", got)
	}
}

func TestUndoGroups(t *testing.T) {
	b := New(Bytes([]byte("abc")))
	b.Insert(3, []byte("d"))
	b.Insert(4, []byte("e")) // same group: no Mark between
	b.Mark()
	b.Delete(0, 1)
	b.Mark()
	if got := content(t, b); got != "bcde" {
		t.Fatalf("got %q", got)
	}
	steps := []string{"abcde", "abc"}
	for _, want := range steps {
		if !b.Undo() {
			t.Fatal("Undo found nothing")
		}
		if got := content(t, b); got != want {
			t.Fatalf("after Undo %q, want %q", got, want)
		}
	}
	if b.Undo() {
		t.Fatal("Undo past the original")
	}
	if !b.Redo() || content(t, b) != "abcde" || !b.Redo() || content(t, b) != "bcde" || b.Redo() {
		t.Fatalf("redo: %q", content(t, b))
	}
	b.Undo()
	b.Insert(0, []byte("X")) // a new edit drops what Redo could do
	if b.Redo() {
		t.Fatal("Redo after a new edit")
	}
	if got := content(t, b); got != "Xabcde" {
		t.Fatalf("got %q", got)
	}
}

func TestUndoLimit(t *testing.T) {
	b := New(Bytes(nil))
	for i := 0; i < MaxUndo+10; i++ {
		b.Insert(b.Len(), []byte{'a'})
		b.Mark()
	}
	n := 0
	for b.Undo() {
		n++
	}
	if n != MaxUndo || b.Len() != 10 {
		t.Fatalf("undid %d steps to length %d; want %d to 10", n, b.Len(), MaxUndo)
	}
}

// Typing appends to the last piece instead of adding one per keystroke.
func TestTypingCoalesces(t *testing.T) {
	b := New(Bytes([]byte("0123456789")))
	for i, c := range []byte("typed text") {
		b.Insert(int64(5+i), []byte{c})
	}
	if got := content(t, b); got != "01234typed text56789" {
		t.Fatalf("got %q", got)
	}
	if n := len(b.pieces); n != 3 {
		t.Fatalf("%d pieces after typing a run, want 3", n)
	}
	b.Mark()
	b.Insert(15, []byte("!")) // a new group must not grow a piece a snapshot shares
	b.Undo()
	if got := content(t, b); got != "01234typed text56789" {
		t.Fatalf("undo after coalesced insert: %q", got)
	}
}

func TestReadAt(t *testing.T) {
	b := New(Bytes([]byte("0123456789")))
	b.Insert(5, []byte("abc"))
	p := make([]byte, 4)
	if n, err := b.ReadAt(p, 3); n != 4 || err != nil || string(p) != "34ab" {
		t.Fatalf("ReadAt(3) = %d, %v, %q", n, err, p)
	}
	if n, err := b.ReadAt(p, 11); n != 2 || err != io.EOF || string(p[:n]) != "89" {
		t.Fatalf("ReadAt(11) = %d, %v, %q", n, err, p[:n])
	}
	if n, err := b.ReadAt(p, 13); n != 0 || err != io.EOF {
		t.Fatalf("ReadAt(end) = %d, %v", n, err)
	}
	if _, err := b.ReadAt(p, -1); err == nil {
		t.Fatal("ReadAt(-1) succeeded")
	}
}

// FuzzEdit checks the piece table against a naive []byte model, undo and
// redo included.
func FuzzEdit(f *testing.F) {
	f.Add([]byte("hello"), []byte{0, 2, 3, 'x', 4, 1, 1, 2, 2, 3, 3})
	f.Add([]byte(""), []byte{0, 0, 5, 'a', 'b', 'c', 'd', 'e', 0, 0, 1, 'z', 4, 2, 3, 3, 2})
	f.Fuzz(func(t *testing.T, orig, ops []byte) {
		b := New(Bytes(bytes.Clone(orig)))
		m := newModel(orig)
		next := func() int {
			if len(ops) == 0 {
				return 0
			}
			c := ops[0]
			ops = ops[1:]
			return int(c)
		}
		for len(ops) > 0 {
			switch next() % 5 {
			case 0:
				off := int64(next()) % (int64(len(m.cur)) + 1)
				n := next() % 8
				p := make([]byte, n)
				for i := range p {
					p[i] = byte(next())
				}
				if err := b.Insert(off, p); err != nil {
					t.Fatalf("Insert(%d, %q): %v", off, p, err)
				}
				m.insert(int(off), p)
			case 1:
				off := int64(next()) % (int64(len(m.cur)) + 1)
				n := int64(next()) % (int64(len(m.cur)) - off + 1)
				if err := b.Delete(off, n); err != nil {
					t.Fatalf("Delete(%d, %d): %v", off, n, err)
				}
				m.delete(int(off), int(n))
			case 2:
				if got, want := b.Undo(), m.undo(); got != want {
					t.Fatalf("Undo = %v, model %v", got, want)
				}
			case 3:
				if got, want := b.Redo(), m.redo(); got != want {
					t.Fatalf("Redo = %v, model %v", got, want)
				}
			case 4:
				b.Mark()
				m.mark()
			}
			if got := content(t, b); got != string(m.cur) {
				t.Fatalf("buffer %q, model %q", got, m.cur)
			}
			if len(m.cur) > 0 { // a window inside, too
				off := next() % len(m.cur)
				p := make([]byte, next()%(len(m.cur)-off+1))
				if n, err := b.ReadAt(p, int64(off)); n != len(p) || (err != nil && err != io.EOF) || !bytes.Equal(p, m.cur[off:off+len(p)]) {
					t.Fatalf("ReadAt(%d, %d) = %d, %v, %q; want %q", off, len(p), n, err, p, m.cur[off:off+len(p)])
				}
			}
		}
	})
}

// model is the obvious, slow buffer: whole copies for undo.
type model struct {
	cur        []byte
	undos, red [][]byte
	open       bool
}

func newModel(orig []byte) *model { return &model{cur: bytes.Clone(orig)} }

func (m *model) begin() {
	if !m.open {
		m.undos = append(m.undos, bytes.Clone(m.cur))
		if len(m.undos) > MaxUndo {
			m.undos = m.undos[1:]
		}
		m.open = true
	}
	m.red = nil
}

func (m *model) insert(off int, p []byte) {
	if len(p) == 0 {
		return
	}
	m.begin()
	m.cur = append(m.cur[:off:off], append(bytes.Clone(p), m.cur[off:]...)...)
}

func (m *model) delete(off, n int) {
	if n == 0 {
		return
	}
	m.begin()
	m.cur = append(m.cur[:off:off], m.cur[off+n:]...)
}

func (m *model) mark() { m.open = false }

func (m *model) undo() bool {
	m.open = false
	if len(m.undos) == 0 {
		return false
	}
	m.red = append(m.red, m.cur)
	m.cur = m.undos[len(m.undos)-1]
	m.undos = m.undos[:len(m.undos)-1]
	return true
}

func (m *model) redo() bool {
	m.open = false
	if len(m.red) == 0 {
		return false
	}
	m.undos = append(m.undos, m.cur)
	m.cur = m.red[len(m.red)-1]
	m.red = m.red[:len(m.red)-1]
	return true
}
