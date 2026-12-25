// Package tui is sumi's terminal face: a file tree, an editor over a piece
// table, and Markdown and HTML previews drawn as text, on a screen that
// sends the terminal only the cells that change.
package tui

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"sumi/internal/autosave"
	"sumi/internal/piece"
	"sumi/internal/root"
)

type pane int

const (
	paneTree pane = iota
	paneEdit
	panePreview
)

type entry struct {
	name string
	dir  bool
}

// The kinds of edit, for grouping undo: a run of typing, or of deleting,
// at one place undoes at once.
const (
	editNone = iota
	editInsert
	editDelete
)

// App is the terminal face's state. It knows nothing of the terminal:
// Key changes it and Draw paints it on a Grid.
type App struct {
	root *root.Root
	ro   bool
	W, H int

	focus       pane
	showTree    bool
	showPreview bool
	quit        bool
	msg         string
	confirm     string // what a repeated key confirms: "quit", or a path to open

	// The tree.
	dir     string
	entries []entry
	sel     int
	treeTop int

	// The editor.
	path      string
	buf       *piece.Buffer
	dirty     bool
	cur       int64 // the cursor's byte offset
	want      int   // the column up and down aim for
	top       int64 // the first visible line's offset
	topLine   int   // and its number, from 0
	left      int   // the first visible column
	lastEdit  int
	lastAt    int64
	groupOpen bool
	undoCur   []int64
	redoCur   []int64
	editW     int
	editH     int

	// The preview.
	ver   int  // bumps on every change to the text
	auto  bool // autosave is on: the status line says so
	pv    []Line
	pvVer int
	pvW   int
	pvTop int
	pvErr string
}

// New makes the face over r, cols × rows, showing the tree's top.
func New(r *root.Root, ro bool, cols, rows int) *App {
	a := &App{root: r, ro: ro, showTree: true, pvVer: -1}
	a.Resize(cols, rows)
	a.chdir("")
	a.msg = "Enter opens · ^S save · ^Z undo · ^Y redo · ^P preview · ^B tree · ^W pane · ^Q quit"
	return a
}

// Resize sets the size.
func (a *App) Resize(cols, rows int) { a.W, a.H = max(cols, 1), max(rows, 1) }

// Quit reports whether the user has quit.
func (a *App) Quit() bool { return a.quit }

// Close releases the open file.
func (a *App) Close() {
	if a.buf != nil {
		a.buf.Close()
		a.buf = nil
	}
}

func (a *App) chdir(dir string) {
	ents, err := a.root.ReadDir(dirArg(dir))
	if err != nil {
		a.msg = "can't list " + dirArg(dir) + ": " + err.Error()
		return
	}
	a.dir, a.entries, a.sel, a.treeTop = dir, a.entries[:0], 0, 0
	for _, e := range ents {
		if e.Name() == ".sumi-trash" || e.Name() == ".git" {
			continue
		}
		a.entries = append(a.entries, entry{e.Name(), e.IsDir()})
	}
	slices.SortStableFunc(a.entries, func(x, y entry) int {
		if x.dir != y.dir {
			if x.dir {
				return -1
			}
			return 1
		}
		return strings.Compare(x.name, y.name)
	})
}

func dirArg(d string) string {
	if d == "" {
		return "."
	}
	return d
}

// Open opens p in the editor.
func (a *App) Open(p string) error {
	f, err := a.root.Open(p)
	if err != nil {
		return err
	}
	var head [8192]byte
	n, _ := io.ReadFull(f, head[:])
	f.Close()
	if bytes.IndexByte(head[:n], 0) >= 0 {
		return fmt.Errorf("%s looks binary; not opened", p)
	}
	b, err := piece.Open(a.root, p)
	if err != nil {
		return err
	}
	a.Close()
	a.path, a.buf, a.dirty = p, b, false
	a.cur, a.want, a.top, a.topLine, a.left = 0, 0, 0, 0, 0
	a.lastEdit, a.groupOpen, a.undoCur, a.redoCur = editNone, false, nil, nil
	a.ver++
	a.pvTop = 0
	a.showPreview = previewKind(p) != "" && a.W >= 100
	a.focus = paneEdit
	return nil
}

// Key handles one key.
func (a *App) Key(k Key) {
	confirm := a.confirm
	a.confirm, a.msg = "", ""
	switch {
	case k.Code == KCtrl && (k.R == 'q' || k.R == 'c'):
		if a.dirty && confirm != "quit" {
			a.confirm = "quit"
			a.msg = "unsaved changes: ^Q again discards them, ^S saves"
			return
		}
		a.quit = true
		return
	case k.Code == KCtrl && k.R == 's':
		a.save()
		return
	case k.Code == KCtrl && k.R == 'p':
		if a.buf == nil || previewKind(a.path) == "" {
			a.msg = "preview is for Markdown and HTML files"
			return
		}
		a.showPreview = !a.showPreview
		if !a.showPreview && a.focus == panePreview {
			a.focus = paneEdit
		}
		return
	case k.Code == KCtrl && k.R == 'b':
		a.showTree = !a.showTree
		if !a.showTree && a.focus == paneTree && a.buf != nil {
			a.focus = paneEdit
		} else if a.showTree && a.buf == nil {
			a.focus = paneTree
		}
		return
	case k.Code == KCtrl && k.R == 'w', k.Code == KTab && a.focus != paneEdit, k.Code == KBacktab:
		a.nextPane()
		return
	case k.Code == KEsc:
		a.showTree, a.focus = true, paneTree
		return
	}
	switch a.focus {
	case paneTree:
		a.treeKey(k, confirm)
	case paneEdit:
		a.editKey(k)
	case panePreview:
		a.previewKey(k)
	}
}

func (a *App) nextPane() {
	order := []pane{}
	if a.showTree {
		order = append(order, paneTree)
	}
	if a.buf != nil {
		order = append(order, paneEdit)
		if a.showPreview {
			order = append(order, panePreview)
		}
	}
	if len(order) == 0 {
		return
	}
	i := slices.Index(order, a.focus)
	a.focus = order[(i+1)%len(order)]
}

func (a *App) treeKey(k Key, confirm string) {
	n := len(a.entries)
	page := max(a.H-3, 1)
	switch k.Code {
	case KUp:
		a.sel--
	case KDown:
		a.sel++
	case KPgUp:
		a.sel -= page
	case KPgDn:
		a.sel += page
	case KHome:
		a.sel = 0
	case KEnd:
		a.sel = n - 1
	case KLeft, KBackspace:
		if a.dir != "" {
			from := path.Base(a.dir)
			a.chdir(parent(a.dir))
			for i, e := range a.entries {
				if e.name == from {
					a.sel = i
				}
			}
		}
	case KEnter, KRight:
		if a.sel < 0 || a.sel >= n {
			return
		}
		e := a.entries[a.sel]
		p := path.Join(a.dir, e.name)
		if e.dir {
			a.chdir(p)
			return
		}
		if p == a.path {
			a.focus = paneEdit
			return
		}
		if a.dirty && confirm != p {
			a.confirm = p
			a.msg = "unsaved changes in " + a.path + ": Enter again discards them, ^S saves"
			return
		}
		if err := a.Open(p); err != nil {
			a.msg = err.Error()
		}
	}
	a.sel = max(min(a.sel, n-1), 0)
}

func parent(d string) string {
	if p := path.Dir(d); p != "." {
		return p
	}
	return ""
}

func (a *App) editKey(k Key) {
	b := a.buf
	if b == nil {
		return
	}
	moved := true
	switch k.Code {
	case KLeft:
		a.cur = prevRune(b, a.cur)
	case KRight:
		a.cur = nextRune(b, a.cur)
	case KUp:
		a.lines(-1)
	case KDown:
		a.lines(1)
	case KPgUp:
		a.lines(-max(a.editH-1, 1))
	case KPgDn:
		a.lines(max(a.editH-1, 1))
	case KHome:
		a.cur = lineStart(b, a.cur)
	case KEnd:
		a.cur = lineEnd(b, a.cur)
	case KCtrl:
		switch k.R {
		case 'a':
			a.cur = lineStart(b, a.cur)
		case 'e':
			a.cur = lineEnd(b, a.cur)
		case 'z':
			a.undo()
		case 'y':
			a.redo()
		case 'd':
			a.deleteAt(a.cur, nextRune(b, a.cur))
			moved = false
		default:
			return
		}
	case KEnter:
		a.insert("\n")
		moved = false
	case KTab:
		a.insert("\t")
		moved = false
	case KRune:
		a.insert(string(k.R))
		moved = false
	case KBackspace:
		a.deleteAt(prevRune(b, a.cur), a.cur)
		moved = false
	case KDelete:
		a.deleteAt(a.cur, nextRune(b, a.cur))
		moved = false
	default:
		return
	}
	if moved {
		a.lastEdit = editNone
		if k.Code != KUp && k.Code != KDown && k.Code != KPgUp && k.Code != KPgDn {
			a.want = colOf(b, lineStart(b, a.cur), a.cur)
		}
	}
}

// lines moves the cursor n lines, keeping to the wanted column.
func (a *App) lines(n int) {
	b := a.buf
	ls := lineStart(b, a.cur)
	for ; n < 0 && ls > 0; n++ {
		ls = lineStart(b, ls-1)
	}
	for ; n > 0; n-- {
		le := lineEnd(b, ls)
		if le >= b.Len() {
			break
		}
		ls = le + 1
	}
	a.cur = offAt(b, ls, lineEnd(b, ls), a.want)
}

// beginEdit groups the edit: a new kind, a new place or a new line starts
// a new undo group.
func (a *App) beginEdit(kind int, at int64, newline bool) bool {
	if a.ro {
		a.msg = "read-only"
		return false
	}
	if kind != a.lastEdit || at != a.lastAt || newline {
		a.buf.Mark()
		a.groupOpen = false
	}
	if !a.groupOpen {
		a.undoCur = append(a.undoCur, a.cur)
		if len(a.undoCur) > piece.MaxUndo {
			a.undoCur = a.undoCur[1:]
		}
		a.redoCur = nil
		a.groupOpen = true
	}
	return true
}

func (a *App) insert(s string) {
	if !a.beginEdit(editInsert, a.cur, s == "\n") {
		return
	}
	if err := a.buf.Insert(a.cur, []byte(s)); err != nil {
		a.msg = err.Error()
		return
	}
	a.cur += int64(len(s))
	a.lastEdit, a.lastAt = editInsert, a.cur
	if s == "\n" {
		a.lastEdit = editNone // the next keystroke starts a new group
	}
	a.changed()
	a.want = colOf(a.buf, lineStart(a.buf, a.cur), a.cur)
}

func (a *App) deleteAt(from, to int64) {
	if to <= from {
		return
	}
	at := a.cur
	if !a.beginEdit(editDelete, at, false) {
		return
	}
	if from < a.top { // keep top on a line start, before the edit
		a.setTop(lineStart(a.buf, from))
	}
	if err := a.buf.Delete(from, to-from); err != nil {
		a.msg = err.Error()
		return
	}
	a.cur = from
	a.lastEdit, a.lastAt = editDelete, a.cur
	a.changed()
	a.want = colOf(a.buf, lineStart(a.buf, a.cur), a.cur)
}

func (a *App) changed() { a.dirty = true; a.ver++ }

func (a *App) undo() {
	if !a.buf.Undo() {
		a.msg = "nothing to undo"
		return
	}
	a.groupOpen, a.lastEdit = false, editNone
	a.redoCur = append(a.redoCur, a.cur)
	if n := len(a.undoCur); n > 0 {
		a.cur, a.undoCur = a.undoCur[n-1], a.undoCur[:n-1]
	}
	a.afterJump()
}

func (a *App) redo() {
	if !a.buf.Redo() {
		a.msg = "nothing to redo"
		return
	}
	a.groupOpen, a.lastEdit = false, editNone
	a.undoCur = append(a.undoCur, a.cur)
	if n := len(a.redoCur); n > 0 {
		a.cur, a.redoCur = a.redoCur[n-1], a.redoCur[:n-1]
	}
	a.afterJump()
}

// afterJump re-anchors the view after the text changed anywhere.
func (a *App) afterJump() {
	a.cur = min(a.cur, a.buf.Len())
	a.top = lineStart(a.buf, min(a.top, a.buf.Len()))
	a.topLine = countLines(a.buf, 0, a.top)
	a.want = colOf(a.buf, lineStart(a.buf, a.cur), a.cur)
	a.changed()
}

func (a *App) setTop(t int64) {
	if t > a.top {
		a.topLine += countLines(a.buf, a.top, t)
	} else if t < a.top {
		a.topLine -= countLines(a.buf, t, a.top)
	}
	a.top = t
}

func (a *App) save() {
	if a.buf == nil {
		a.msg = "no file open"
		return
	}
	if a.ro {
		a.msg = "read-only"
		return
	}
	n, err := a.write()
	if err != nil {
		a.msg = "save failed: " + err.Error()
		return
	}
	a.msg = fmt.Sprintf("saved %s, %d bytes", a.path, n)
}

// write saves the buffer over its file, keeping the file's permissions.
func (a *App) write() (int64, error) {
	perm := fs.FileMode(0o644)
	if fi, err := a.root.Stat(a.path); err == nil {
		perm = fi.Mode().Perm()
	}
	n := a.buf.Len()
	if err := a.root.WriteFrom(a.path, io.NewSectionReader(a.buf, 0, n), n, perm); err != nil {
		return 0, err
	}
	a.dirty = false
	return n, nil
}

// Edits is a count that changes whenever the open text does, and Dirty
// says whether it is unsaved: together, when autosave has work.
func (a *App) Edits() int  { return a.ver }
func (a *App) Dirty() bool { return a.dirty }

// SetAutosave marks the status line: the editor saves on its own.
func (a *App) SetAutosave(on bool) { a.auto = on && !a.ro }

// AutoSave is autosave's save: unsaved text is written, and there is
// nothing to do (no error) when the text is already saved.
func (a *App) AutoSave() error {
	if a.buf == nil || a.ro || !a.dirty {
		return nil
	}
	n, err := a.write()
	if err == nil {
		a.msg = fmt.Sprintf("autosaved %s, %d bytes", a.path, n)
	}
	return err
}

// AutoNote shows what autosave's retries are doing.
func (a *App) AutoNote(e autosave.Event) {
	switch e.Kind {
	case autosave.Saved:
		if e.Tries > 1 && a.msg != "" {
			a.msg += fmt.Sprintf(", after %d tries", e.Tries)
		}
	case autosave.Retrying:
		a.msg = fmt.Sprintf("autosave failed (try %d): %v; again in %v", e.Tries, e.Err, e.Wait)
	case autosave.GaveUp:
		a.msg = fmt.Sprintf("autosave gave up after %d tries: %v; ^S saves", e.Tries, e.Err)
	}
}

func (a *App) previewKey(k Key) {
	page := max(a.H-2, 1)
	switch k.Code {
	case KUp:
		a.pvTop--
	case KDown:
		a.pvTop++
	case KPgUp:
		a.pvTop -= page
	case KPgDn, KRune:
		if k.Code == KRune && k.R != ' ' {
			return
		}
		a.pvTop += page
	case KHome:
		a.pvTop = 0
	case KEnd:
		a.pvTop = len(a.pv)
	}
	a.pvTop = max(min(a.pvTop, len(a.pv)-1), 0)
}

// Styles of the chrome.
var (
	stSep    = Style{FG: Gray}
	stDir    = Style{A: Bold, FG: Blue}
	stSel    = Style{A: Reverse}
	stSelDim = Style{A: Reverse | Dim}
	stTitle  = Style{A: Bold}
	stStatus = Style{A: Reverse}
	stGutter = Style{FG: Gray}
	stMore   = Style{FG: Gray}
)

// minPane is the narrowest an editor or preview pane is worth showing.
const minPane = 20

// panes lays out the tree, editor and preview widths; 0 hides a pane.
// Too narrow for them all, the focused pane gets the room: the editor
// with the cursor is never the one hidden.
func (a *App) panes() (tw, ew, pw int) {
	if a.buf == nil {
		if a.showTree {
			return a.W, 0, 0
		}
		return 0, 0, 0
	}
	if a.showTree {
		tw = min(max(a.W/5, 16), 32)
		if a.W-tw-1 < minPane { // no room beside it
			if a.focus == paneTree {
				return a.W, 0, 0
			}
			tw = 0
		}
	}
	rest := a.W - tw
	if tw > 0 {
		rest-- // the separator
	}
	if a.showPreview {
		if rest >= 2*minPane+1 {
			ew = rest / 2
			return tw, ew, rest - ew - 1
		}
		if a.focus == panePreview {
			return tw, 0, rest
		}
	}
	return tw, rest, 0
}

// Draw paints the whole face on g, which must be W × H.
func (a *App) Draw(g *Grid) (curX, curY int, curOn bool) {
	g.Clear()
	h := a.H - 1 // the last row is the status bar
	tw, ew, pw := a.panes()
	x := 0
	if tw > 0 {
		a.drawTree(g, 0, tw, h)
		x = tw
		if ew > 0 {
			g.Fill(x, 0, 1, h, '│', stSep)
			x++
		}
	}
	if ew > 0 {
		curX, curY, curOn = a.drawEditor(g, x, ew, h)
		x += ew
		if pw > 0 {
			g.Fill(x, 0, 1, h, '│', stSep)
			x++
		}
	}
	if pw > 0 {
		a.drawPreview(g, x, pw, h)
	}
	a.drawStatus(g, h)
	return curX, curY, curOn && a.focus == paneEdit
}

func (a *App) drawTree(g *Grid, x0, w, h int) {
	title := "/" + a.dir
	g.Text(x0, 0, clip(title, w), stTitle, x0+w)
	rows := h - 1
	if a.sel < a.treeTop {
		a.treeTop = a.sel
	}
	if rows > 0 && a.sel >= a.treeTop+rows {
		a.treeTop = a.sel - rows + 1
	}
	for i := 0; i < rows && a.treeTop+i < len(a.entries); i++ {
		e := a.entries[a.treeTop+i]
		name, st := e.name, Style{}
		if e.dir {
			name, st = name+"/", stDir
		}
		if path.Join(a.dir, e.name) == a.path {
			name = "• " + name
		} else {
			name = "  " + name
		}
		if a.treeTop+i == a.sel {
			st = stSelDim
			if a.focus == paneTree {
				st = stSel
			}
			g.Fill(x0, i+1, w, 1, ' ', st)
		}
		g.Text(x0, i+1, name, st, x0+w)
	}
	if len(a.entries) == 0 {
		g.Text(x0, 1, "  (empty)", stMore, x0+w)
	}
}

func (a *App) drawEditor(g *Grid, x0, w, h int) (int, int, bool) {
	b := a.buf
	gutter := len(fmt.Sprint(a.topLine+h)) + 1
	gutter = max(gutter, 4)
	tw := w - gutter
	if tw < 1 || h < 1 {
		return 0, 0, false
	}
	a.editW, a.editH = tw, h
	a.scrollIntoView(h, tw)
	p, cy := a.top, -1
	curLS := lineStart(b, a.cur)
	curCol := colOf(b, curLS, a.cur)
	for row := 0; row < h; row++ {
		le := lineEnd(b, p)
		num := fmt.Sprintf("%*d ", gutter-1, a.topLine+row+1)
		g.Text(x0, row, num, stGutter, x0+gutter)
		x := x0 + gutter
		more := false
		walk(b, p, le, func(_ int64, r rune, col int) bool {
			cw := cellWidth(r, col)
			if col+cw <= a.left {
				return true
			}
			if col-a.left+cw > tw {
				more = true
				return false
			}
			if r == '\t' || col < a.left { // a tab, or a wide rune cut by the left edge
				g.Fill(x+max(col-a.left, 0), row, col+cw-max(col, a.left), 1, ' ', Style{})
			} else {
				g.Set(x+col-a.left, row, r, Style{})
			}
			return true
		})
		if more {
			g.Set(x0+w-1, row, '›', stMore)
		}
		if p == curLS {
			cy = row
		}
		if le >= b.Len() { // the last line; after a final newline it's empty
			break
		}
		p = le + 1
	}
	if cy < 0 {
		return 0, 0, false
	}
	return x0 + gutter + curCol - a.left, cy, true
}

// scrollIntoView moves top and left so the cursor shows.
func (a *App) scrollIntoView(h, w int) {
	b := a.buf
	ls := lineStart(b, a.cur)
	if ls < a.top {
		a.setTop(ls)
	} else {
		n, p := 0, a.top
		for p < ls && n < h {
			p = lineEnd(b, p) + 1
			n++
		}
		if n >= h {
			t := ls
			for i := 0; i < h-1 && t > 0; i++ {
				t = lineStart(b, t-1)
			}
			a.setTop(t)
		}
	}
	col := colOf(b, ls, a.cur)
	if col < a.left {
		a.left = col
	} else if col >= a.left+w {
		a.left = col - w + 1
	}
}

func (a *App) drawPreview(g *Grid, x0, w, h int) {
	if a.pvVer != a.ver || a.pvW != w {
		lines, err := renderPreview(a.buf, a.buf.Len(), previewKind(a.path), w-1)
		a.pv, a.pvVer, a.pvW, a.pvErr = lines, a.ver, w, ""
		if err != nil {
			a.pvErr = err.Error()
		}
	}
	if a.pvErr != "" {
		g.Text(x0, 0, clip("preview: "+a.pvErr, w), Style{FG: Red}, x0+w)
		return
	}
	a.pvTop = max(min(a.pvTop, len(a.pv)-1), 0)
	for row := 0; row < h && a.pvTop+row < len(a.pv); row++ {
		x := x0 + 1
		for _, sp := range a.pv[a.pvTop+row] {
			x = g.Text(x, row, sp.Text, sp.S, x0+w)
		}
	}
	if a.focus == panePreview {
		g.Set(x0, 0, '▌', Style{FG: Blue})
	}
}

func (a *App) drawStatus(g *Grid, y int) {
	g.Fill(0, y, a.W, 1, ' ', stStatus)
	left := " "
	if a.path != "" {
		left += a.path
		if a.dirty {
			left += " [+]"
		}
		if a.auto {
			left += " [auto]"
		}
	} else {
		left += "sumi"
	}
	if a.ro {
		left += " [RO]"
	}
	right := ""
	if a.buf != nil {
		ls := lineStart(a.buf, a.cur)
		line := a.topLine + countLines(a.buf, a.top, ls) + 1
		if ls < a.top {
			line = countLines(a.buf, 0, ls) + 1
		}
		right = fmt.Sprintf("Ln %d, Col %d ", line, colOf(a.buf, ls, a.cur)+1)
	}
	x := g.Text(0, y, left, stStatus, a.W)
	if a.msg != "" && x+2 < a.W-textWidth(right) {
		g.Text(x+2, y, a.msg, stStatus, a.W-textWidth(right)-1)
	}
	if textWidth(right) < a.W-x {
		g.Text(a.W-textWidth(right), y, right, stStatus, a.W)
	}
}
