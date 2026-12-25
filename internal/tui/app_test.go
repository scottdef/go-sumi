package tui

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sumi/internal/autosave"
	"sumi/internal/root"
)

func testTree(t testing.TB, files map[string]string) *root.Root {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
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

type harness struct {
	t   testing.TB
	app *App
	g   Grid
	cx  int
	cy  int
	con bool
}

func newHarness(t testing.TB, r *root.Root, ro bool, w, h int) *harness {
	x := &harness{t: t, app: New(r, ro, w, h), g: newGrid(w, h)}
	t.Cleanup(x.app.Close)
	x.draw()
	return x
}

func (x *harness) draw() string {
	x.cx, x.cy, x.con = x.app.Draw(&x.g)
	return x.g.String()
}

// keys sends terminal input, as the user would type it.
func (x *harness) keys(s string) string {
	ks, rest := parseKeys([]byte(s), true)
	if len(rest) > 0 {
		x.t.Fatalf("unparsed %q", rest)
	}
	for _, k := range ks {
		x.app.Key(k)
		x.draw()
	}
	return x.g.String()
}

func (x *harness) text() string {
	b := x.app.buf
	p := make([]byte, b.Len())
	b.ReadAt(p, 0)
	return string(p)
}

func (x *harness) row(y int) string { return strings.Split(x.g.String(), "\n")[y] }

const (
	up, down, left, right = "\x1b[A", "\x1b[B", "\x1b[D", "\x1b[C"
	home, end, pgdn       = "\x1b[H", "\x1b[F", "\x1b[6~"
	ctrlS, ctrlZ, ctrlY   = "\x13", "\x1a", "\x19"
	ctrlQ, ctrlP, ctrlW   = "\x11", "\x10", "\x17"
	bs, del, enter        = "\x7f", "\x1b[3~", "\r"
)

func TestOpenEditSave(t *testing.T) {
	r := testTree(t, map[string]string{
		"a.md": "# Hi\n\nsome *text*\n", "b.go": "package b\n", "sub/c.txt": "c", "bin.dat": "x\x00y",
	})
	x := newHarness(t, r, false, 100, 12)
	screen := x.draw()
	for _, want := range []string{"/", "sub/", "a.md", "b.go", "Enter opens"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("tree lacks %q:\n%s", want, screen)
		}
	}
	if strings.Index(screen, "sub/") > strings.Index(screen, "a.md") {
		t.Fatal("directories should list first")
	}
	x.keys(down + enter) // a.md
	if x.app.path != "a.md" || x.app.focus != paneEdit || !x.app.showPreview {
		t.Fatalf("path %q focus %v preview %v", x.app.path, x.app.focus, x.app.showPreview)
	}
	screen = x.keys("Oh, ")
	if x.text() != "Oh, # Hi\n\nsome *text*\n" {
		t.Fatalf("buffer %q", x.text())
	}
	if !strings.Contains(x.row(0), "│  1 Oh, # Hi") || !strings.Contains(x.row(11), "a.md [+]") || !strings.Contains(x.row(11), "Ln 1, Col 5") {
		t.Fatalf("screen:\n%s", screen)
	}
	if x.cy != 0 || !x.con {
		t.Fatalf("cursor at %d,%d on %v", x.cx, x.cy, x.con)
	}
	// The preview shows the rendered text, styled.
	if !strings.Contains(screen, "Oh, # Hi") || !strings.Contains(screen, "some text") {
		t.Fatalf("preview missing:\n%s", screen)
	}
	x.keys(ctrlZ + enter + "# Title" + ctrlS)
	if !strings.Contains(x.row(11), "saved a.md") {
		t.Fatalf("status %q", x.row(11))
	}
	f, _ := r.Open("a.md")
	disk, _ := io.ReadAll(f)
	f.Close()
	if string(disk) != "\n# Title# Hi\n\nsome *text*\n" {
		t.Fatalf("on disk %q", disk)
	}
	found := false
	for y := 0; y < 11; y++ {
		for xx := 50; xx < 99; xx++ {
			if c := x.g.At(xx, y); c.R == 'T' && c.S == (Style{A: Bold | Underline, FG: Magenta}) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("no styled heading in the preview:\n%s", x.draw())
	}

	x.keys("\x1b") // Esc: back to the tree
	if x.app.focus != paneTree {
		t.Fatal("Esc didn't focus the tree")
	}
	x.keys(down + down + enter)
	if !strings.Contains(x.row(11), "binary") || x.app.path != "a.md" {
		t.Fatalf("opening a binary: %q, path %q", x.row(11), x.app.path)
	}
	x.keys(home + enter + down + enter) // into sub/, open c.txt
	if x.app.path != "sub/c.txt" || x.app.showPreview {
		t.Fatalf("path %q preview %v", x.app.path, x.app.showPreview)
	}
}

func TestUndoRedoCursor(t *testing.T) {
	r := testTree(t, map[string]string{"f.txt": "0123\n"})
	x := newHarness(t, r, false, 60, 6)
	x.keys(enter)
	x.keys(end + "abc" + left + "d") // two groups: "abc", then "d" elsewhere
	if x.text() != "0123abdc\n" {
		t.Fatalf("buffer %q", x.text())
	}
	x.keys(ctrlZ)
	if x.text() != "0123abc\n" || x.app.cur != 6 {
		t.Fatalf("after undo: %q cursor %d", x.text(), x.app.cur)
	}
	x.keys(ctrlZ)
	if x.text() != "0123\n" || x.app.cur != 4 {
		t.Fatalf("after undo: %q cursor %d", x.text(), x.app.cur)
	}
	x.keys(ctrlY + ctrlY)
	if x.text() != "0123abdc\n" || x.app.cur != 7 {
		t.Fatalf("after redo: %q cursor %d", x.text(), x.app.cur)
	}
	x.keys(bs + bs + del)
	if x.text() != "0123a\n" {
		t.Fatalf("after deletes: %q", x.text())
	}
	x.keys(ctrlZ)
	if x.text() != "0123abdc\n" {
		t.Fatalf("a run of deletes undoes at once: %q", x.text())
	}
}

func TestQuitAsksWhenDirty(t *testing.T) {
	r := testTree(t, map[string]string{"f.txt": "x"})
	x := newHarness(t, r, false, 60, 6)
	x.keys(enter + "y" + ctrlQ)
	if x.app.Quit() || !strings.Contains(x.row(5), "unsaved") {
		t.Fatalf("quit with unsaved changes: %v, %q", x.app.Quit(), x.row(5))
	}
	x.keys("z" + ctrlQ) // any other key cancels the confirmation
	if x.app.Quit() {
		t.Fatal("quit without a second ^Q")
	}
	x.keys(ctrlQ)
	if !x.app.Quit() {
		t.Fatal("^Q twice didn't quit")
	}
}

func TestReadOnly(t *testing.T) {
	r := testTree(t, map[string]string{"f.txt": "x"})
	x := newHarness(t, r, true, 60, 6)
	x.keys(enter + "y" + ctrlS)
	if x.text() != "x" || !strings.Contains(x.row(5), "read-only") {
		t.Fatalf("read-only: %q, status %q", x.text(), x.row(5))
	}
}

func TestScrollAndColumns(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 200; i++ {
		b.WriteString("line " + strings.Repeat("x", i%7) + "\n")
	}
	b.WriteString("\t日本\tend")
	r := testTree(t, map[string]string{"long.txt": b.String()})
	x := newHarness(t, r, false, 40, 10)
	x.keys(enter + pgdn + pgdn)
	if !strings.Contains(x.row(9), "Ln 17,") || x.app.topLine != 8 {
		t.Fatalf("after two pages: %q top line %d\n%s", x.row(9), x.app.topLine, x.draw())
	}
	if !strings.Contains(x.row(0), "│  9 line") {
		t.Fatalf("first row %q", x.row(0))
	}
	x.keys("\x1b[4~" + strings.Repeat(down, 300) + end)
	if !strings.Contains(x.row(9), "Ln 201, Col 16") {
		t.Fatalf("tab and wide columns: %q", x.row(9))
	}
	if !strings.Contains(x.draw(), "│201     日本    end") {
		t.Fatalf("tabs drawn wrong:\n%s", x.draw())
	}
	x.keys(home + up + up)
	if x.app.topLine != countLines(x.app.buf, 0, x.app.top) {
		t.Fatalf("topLine %d, but top is on line %d", x.app.topLine, countLines(x.app.buf, 0, x.app.top))
	}
	for i := 0; i < 50; i++ {
		x.keys(ctrlZ + "\x1b[5~")
	}
}

// FuzzApp types at random and checks the editor's invariants: the cursor
// stays in the text and on screen, the view's line number matches, and a
// save writes exactly the buffer.
func FuzzApp(f *testing.F) {
	f.Add([]byte("\r abc\x7f\x1b[A\r\x1a\x19\x1b[6~\x1b[3~\t日\x13"), uint8(30), uint8(8))
	f.Add([]byte("\r\x1b[F\r\r\r\x1a\x1a\x1a\x1b[5~\x1b[B\x1b[B\x10\x17\x1b[B"), uint8(100), uint8(5))
	f.Fuzz(func(t *testing.T, in []byte, w, h uint8) {
		r := testTree(t, map[string]string{"a.md": "# t\n\nx\ty\n日本\n", "b.txt": ""})
		x := newHarness(t, r, false, int(w%120)+10, int(h%30)+3)
		x.keys("\x1b[B\r") // open a.md
		ks, _ := parseKeys(in, true)
		for _, k := range ks {
			if k.Code == KCtrl && (k.R == 'q' || k.R == 'c' || k.R == 'b') || k.Code == KEsc {
				continue
			}
			x.app.Key(k)
			x.draw()
			a := x.app
			if a.buf == nil {
				continue
			}
			if a.cur < 0 || a.cur > a.buf.Len() {
				t.Fatalf("cursor %d outside 0..%d", a.cur, a.buf.Len())
			}
			if a.top != lineStart(a.buf, a.top) || a.topLine != countLines(a.buf, 0, a.top) {
				t.Fatalf("top %d (line %d) isn't a line start or its number is off", a.top, a.topLine)
			}
			if a.focus == paneEdit && !x.con {
				t.Fatalf("cursor off screen in the editor")
			}
		}
		if x.app.buf != nil && !x.app.ro {
			x.app.save()
			f, err := r.Open(x.app.path)
			if err != nil {
				t.Fatal(err)
			}
			disk, _ := io.ReadAll(f)
			f.Close()
			if string(disk) != x.text() {
				t.Fatalf("saved %q, buffer %q", disk, x.text())
			}
		}
	})
}

// Autosave's half in the app: it saves only unsaved text, says so, and
// shows the policy's retries; ^Q quits at once once autosave has saved.
func TestAutoSave(t *testing.T) {
	r := testTree(t, map[string]string{"a.md": "# Hi\n"})
	x := newHarness(t, r, false, 100, 12)
	x.app.SetAutosave(true)
	if err := x.app.AutoSave(); err != nil {
		t.Fatalf("nothing open: %v", err)
	}
	x.keys(enter)
	v := x.app.Edits()
	x.keys("ok ")
	if x.app.Edits() == v || !x.app.Dirty() || !strings.Contains(x.row(11), "a.md [+] [auto]") {
		t.Fatalf("edits %d→%d dirty %v status %q", v, x.app.Edits(), x.app.Dirty(), x.row(11))
	}

	dir := r.Dir()
	os.Chmod(dir, 0o555) // the save's temp file can't be made: as if the disk went away
	err := x.app.AutoSave()
	os.Chmod(dir, 0o755)
	if err == nil {
		t.Skip("a read-only directory still took the save (running as root?)")
	}
	x.app.AutoNote(autosave.Event{Kind: autosave.Retrying, Tries: 1, Err: err, Wait: time.Second})
	if !x.app.Dirty() || !strings.Contains(x.draw(), "autosave failed (try 1)") || !strings.Contains(x.app.msg, "again in 1s") {
		t.Fatalf("after a failed autosave: dirty %v, %q", x.app.Dirty(), x.app.msg)
	}
	x.app.AutoNote(autosave.Event{Kind: autosave.GaveUp, Tries: 14, Err: err})
	if !strings.Contains(x.app.msg, "gave up after 14 tries") || !strings.Contains(x.app.msg, "^S saves") {
		t.Fatalf("gave up: %q", x.app.msg)
	}

	if err := x.app.AutoSave(); err != nil {
		t.Fatal(err)
	}
	x.app.AutoNote(autosave.Event{Kind: autosave.Saved, Tries: 2})
	got, _ := os.ReadFile(filepath.Join(dir, "a.md"))
	if string(got) != "ok # Hi\n" || x.app.Dirty() || x.app.msg != "autosaved a.md, 8 bytes, after 2 tries" {
		t.Fatalf("file %q dirty %v msg %q", got, x.app.Dirty(), x.app.msg)
	}
	x.keys(ctrlQ)
	if !x.app.Quit() {
		t.Fatal("^Q should quit at once after an autosave")
	}

	ro := newHarness(t, r, true, 100, 12)
	ro.app.SetAutosave(true)
	if ro.app.auto || strings.Contains(ro.draw(), "[auto]") {
		t.Fatal("read-only: no autosave")
	}
}
