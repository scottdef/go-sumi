package viewer

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"math"
	"path"
	"runtime/debug"
	"strings"

	"sumi/internal/glass/css"
	ghtml "sumi/internal/glass/html"
	"sumi/internal/glass/layout"
	"sumi/internal/glass/paint"
	"sumi/internal/glass/screen"
	"sumi/internal/root"
)

// Viewer is one glass session: the page shown, where it is scrolled, the
// pages before it, and the link the keyboard has picked.
type Viewer struct {
	root  *root.Root
	fonts layout.Fonts

	w, h    int
	cur     *doc
	page    *layout.Page
	painter *paint.Painter
	scroll  int
	focus   int // index into page.Links, or -1
	history []place
	note    string // a message for the status bar until the next key

	status     *paint.Painter
	statusText string
	stripBuf   []byte
	fresh      bool // laid out since the last frame
}

type place struct {
	path   string
	scroll int
}

// StatusHeight is the status bar's height in px.
const StatusHeight = 24

// StripRows is how many rows are painted at once.
const StripRows = 32

// New returns a viewer on r, showing start (a root-relative slash path).
func New(r *root.Root, fonts layout.Fonts, start string, w, h int) (*Viewer, error) {
	v := &Viewer{root: r, fonts: fonts, w: max(w, 1), h: max(h, StatusHeight+1), focus: -1}
	if err := v.open(start); err != nil {
		return nil, err
	}
	return v, nil
}

func (v *Viewer) viewH() int { return v.h - StatusHeight }

// Path is the document shown.
func (v *Viewer) Path() string { return v.cur.path }

// Title is the page's title, or its path.
func (v *Viewer) Title() string {
	if v.page != nil && v.page.Title != "" {
		return v.page.Title
	}
	return v.cur.path
}

// Scroll is how far down the page the view starts, in px.
func (v *Viewer) Scroll() int { return v.scroll }

// Page is the laid-out page.
func (v *Viewer) Page() *layout.Page { return v.page }

// open loads p as the current document, at the top.
func (v *Viewer) open(p string) error {
	d, err := load(v.root, p)
	if err != nil {
		return err
	}
	v.cur, v.scroll, v.focus = d, 0, -1
	v.layout()
	return nil
}

// layout lays the current document out at the view's width. The tree is
// dropped afterwards: a later layout loads it again, which costs less
// than keeping it.
func (v *Viewer) layout() {
	d := v.cur
	if d.tree == nil {
		nd, err := load(v.root, d.path)
		if err != nil {
			v.note = err.Error()
			return
		}
		d.tree, d.sheets, d.deps = nd.tree, nd.sheets, nd.deps
	}
	// Let the old page go first: holding both through a relayout is the
	// peak of a resize.
	v.page, v.painter = nil, nil
	env := css.Env{Media: css.Media{Width: float64(v.w), Height: float64(v.viewH())}}
	st := css.Compute(d.tree, d.sheets, env)
	v.page = layout.Layout(d.tree, st, layout.Config{Width: float64(v.w), Height: float64(v.viewH()),
		Fonts: v.fonts, Image: layout.RootImages(v.root, d.path)})
	v.painter = paint.New(v.page)
	d.tree, d.sheets = nil, nil
	v.clamp()
	v.fresh = true
}

func (v *Viewer) maxScroll() int { return max(0, int(math.Ceil(v.page.Height))-v.viewH()) }

func (v *Viewer) clamp() { v.scroll = min(max(v.scroll, 0), v.maxScroll()) }

// Resize lays the page out again for a new screen size, keeping the same
// fraction of it in view.
func (v *Viewer) Resize(w, h int) {
	w, h = max(w, 1), max(h, StatusHeight+1)
	if w == v.w && h == v.h {
		return
	}
	frac := 0.0
	if m := v.maxScroll(); m > 0 {
		frac = float64(v.scroll) / float64(m)
	}
	widthChanged := w != v.w
	v.w, v.h = w, h
	if widthChanged {
		v.layout()
	}
	v.scroll = int(math.Round(frac * float64(v.maxScroll())))
	v.clamp()
}

// Changed reports that path p changed under the root; the page reloads
// if it is the page or one of its stylesheets, keeping its place.
func (v *Viewer) Changed(p string) bool {
	if p != "." && !contains(v.cur.deps, p) && !(v.cur.path == "." || isDirOf(v.cur.path, p)) {
		return false
	}
	keep := v.scroll
	if err := v.reload(); err != nil {
		v.note = err.Error()
		return true
	}
	v.scroll = keep
	v.clamp()
	return true
}

func (v *Viewer) reload() error {
	d, err := load(v.root, v.cur.path)
	if err != nil {
		return err
	}
	v.cur = d
	v.focus = -1
	v.layout()
	return nil
}

func contains(s []string, p string) bool {
	for _, x := range s {
		if x == p {
			return true
		}
	}
	return false
}

// isDirOf: a listing reloads when an entry of its directory changes.
func isDirOf(dir, p string) bool {
	st := strings.TrimSuffix(dir, "/")
	return path.Dir(p) == st
}

// Key handles a key press and reports whether glass should quit.
func (v *Viewer) Key(k screen.Key) bool {
	v.note = ""
	step := 48
	page := v.viewH() - 48
	switch k.Code {
	case screen.Ctrl:
		switch k.R {
		case 'c', 'q':
			return true
		case 'd':
			v.scrollBy(page / 2)
		case 'u':
			v.scrollBy(-page / 2)
		}
	case screen.Rune:
		switch k.R {
		case 'q':
			return true
		case 'j':
			v.scrollBy(step)
		case 'k':
			v.scrollBy(-step)
		case ' ':
			v.scrollBy(page)
		case 'g':
			v.scroll = 0
		case 'G':
			v.scroll = v.maxScroll()
		case 'r':
			if err := v.reload(); err != nil {
				v.note = err.Error()
			}
		}
	case screen.Esc:
		v.focus = -1
	case screen.Down:
		v.scrollBy(step)
	case screen.Up:
		v.scrollBy(-step)
	case screen.PgDn:
		v.scrollBy(page)
	case screen.PgUp:
		v.scrollBy(-page)
	case screen.Home:
		v.scroll = 0
	case screen.End:
		v.scroll = v.maxScroll()
	case screen.Tab:
		v.moveFocus(1)
	case screen.Backtab:
		v.moveFocus(-1)
	case screen.Enter:
		if v.focus >= 0 {
			v.follow(v.page.Links[v.focus].Href)
		}
	case screen.Backspace, screen.Left:
		v.back()
	}
	return false
}

func (v *Viewer) scrollBy(dy int) {
	v.scroll += dy
	v.clamp()
}

// ScrollWheel scrolls by wheel notches.
func (v *Viewer) ScrollWheel(n int) { v.scrollBy(n * 72) }

// moveFocus picks the next link (dir 1) or the previous one (−1) from the
// one picked, or from the top of the view, and scrolls it into view.
func (v *Viewer) moveFocus(dir int) {
	links := v.page.Links
	if len(links) == 0 {
		v.note = "no links on this page"
		return
	}
	i := v.focus
	if i < 0 || !v.visible(i) {
		// Start from the first link in view, going forwards or back.
		i = -1
		for j := range links {
			if v.visible(j) {
				i = j
				break
			}
		}
		if i >= 0 && dir < 0 {
			i++
		}
		if i < 0 {
			i = 0
			if dir > 0 {
				i = -1
			}
		}
		if dir > 0 {
			i--
		}
	}
	for n := 0; n < len(links); n++ {
		i = (i + dir + len(links)) % len(links)
		if len(links[i].Rects) > 0 {
			break
		}
	}
	v.focus = i
	if r := links[i].Rects; len(r) > 0 && !v.visible(i) {
		v.scroll = int(r[0].Y) - v.viewH()/3
		v.clamp()
	}
}

func (v *Viewer) visible(i int) bool {
	for _, r := range v.page.Links[i].Rects {
		if r.Y+r.H > float64(v.scroll) && r.Y < float64(v.scroll+v.viewH()) {
			return true
		}
	}
	return false
}

// Click follows the link at (x, y) on the screen, if there is one.
func (v *Viewer) Click(x, y int) {
	v.note = ""
	px, py := float64(x), float64(y+v.scroll)
	for i, l := range v.page.Links {
		for _, r := range l.Rects {
			if px >= r.X && px < r.X+r.W && py >= r.Y && py < r.Y+r.H {
				v.focus = i
				v.follow(l.Href)
				return
			}
		}
	}
}

// follow opens href if it stays inside the root; anything else is shown
// in the status bar, never opened.
func (v *Viewer) follow(href string) {
	if strings.HasPrefix(href, "#") {
		v.note = "in-page anchors aren't followed yet: " + href
		return
	}
	p, ok := resolve(v.cur.dir, href)
	if !ok {
		v.note = "not opened (outside the root): " + href
		return
	}
	from := place{v.cur.path, v.scroll}
	if err := v.open(p); err != nil {
		v.note = err.Error()
		return
	}
	v.history = append(v.history, from)
	if len(v.history) > 100 {
		v.history = v.history[1:]
	}
}

func (v *Viewer) back() {
	n := len(v.history)
	if n == 0 {
		v.note = "no page to go back to"
		return
	}
	pl := v.history[n-1]
	v.history = v.history[:n-1]
	if err := v.open(pl.path); err != nil {
		v.note = err.Error()
		return
	}
	v.scroll = pl.scroll
	v.clamp()
}

var focusColor = color.RGBA{0x2b, 0x57, 0x97, 0xff}

// Draw paints the view and the status bar onto scr in strips and ends
// the frame.
func (v *Viewer) Draw(scr screen.Screen) error {
	vh := v.viewH()
	if need := v.w * 4 * StripRows; cap(v.stripBuf) < need {
		v.stripBuf = make([]byte, need)
	}
	for y := 0; y < vh; y += StripRows {
		rows := min(StripRows, vh-y)
		strip := &image.RGBA{Pix: v.stripBuf[:v.w*4*rows], Stride: v.w * 4, Rect: image.Rect(0, y, v.w, y+rows)}
		v.painter.Paint(strip, 0, v.scroll)
		v.drawFocus(strip)
		if err := scr.Draw(strip); err != nil {
			return err
		}
	}
	strip := &image.RGBA{Pix: v.stripBuf[:v.w*4*StatusHeight], Stride: v.w * 4, Rect: image.Rect(0, vh, v.w, v.h)}
	v.statusPainter().Paint(strip, 0, -vh)
	if err := scr.Draw(strip); err != nil {
		return err
	}
	err := scr.Flush()
	if v.fresh {
		// Parsing, layout and a page's first frame leave several times the
		// page in garbage, which the runtime would hand back to the OS only
		// minutes later. A viewer then sits idle with the page on screen,
		// so give it back now: one GC of a few MiB per load or resize,
		// never per scrolled frame.
		v.fresh = false
		debug.FreeOSMemory()
	}
	return err
}

// drawFocus outlines the picked link's boxes.
func (v *Viewer) drawFocus(strip *image.RGBA) {
	if v.focus < 0 || v.focus >= len(v.page.Links) {
		return
	}
	u := image.NewUniform(focusColor)
	for _, r := range v.page.Links[v.focus].Rects {
		x0, y0 := int(math.Floor(r.X))-2, int(math.Floor(r.Y))-v.scroll-1
		x1, y1 := int(math.Ceil(r.X+r.W))+2, int(math.Ceil(r.Y+r.H))-v.scroll+1
		for _, e := range []image.Rectangle{
			image.Rect(x0, y0, x1, y0+2), image.Rect(x0, y1-2, x1, y1),
			image.Rect(x0, y0, x0+2, y1), image.Rect(x1-2, y0, x1, y1),
		} {
			draw.Draw(strip, e.Intersect(strip.Rect), u, image.Point{}, draw.Src)
		}
	}
}

// StatusText is what the status bar says.
func (v *Viewer) StatusText() string {
	pct := 100
	if m := v.maxScroll(); m > 0 {
		pct = v.scroll * 100 / m
	}
	right := fmt.Sprintf("%d%%", pct)
	left := v.cur.path
	switch {
	case v.note != "":
		left = v.note
	case v.focus >= 0 && v.focus < len(v.page.Links):
		left = "→ " + v.page.Links[v.focus].Href + "   (Enter follows)"
	default:
		left += "   ↑↓ PgUp PgDn Home End · Tab links · Enter follow · ← back · q quit"
	}
	return left + "\x00" + right
}

// statusPainter lays the status bar out as a small page of its own, so
// it is drawn by the same pipeline as everything else.
func (v *Viewer) statusPainter() *paint.Painter {
	text := v.StatusText()
	if v.status != nil && text == v.statusText {
		return v.status
	}
	left, right, _ := strings.Cut(text, "\x00")
	// A two-cell table puts the percentage at the right edge.
	src := `<body style="margin:0;background:#2d2b28;color:#e7e4dd;font-size:13px;line-height:24px">` +
		`<table style="width:100%;border-collapse:collapse"><tr><td style="padding:0 8px;white-space:nowrap">` +
		html.EscapeString(left) + `</td><td style="padding:0 8px;text-align:right;white-space:nowrap;width:60px">` +
		html.EscapeString(right) + `</td></tr></table>`
	doc, _ := ghtml.ParseLimits(strings.NewReader(src), ghtml.DefaultLimits)
	st := css.Compute(doc, nil, css.Env{Media: css.Media{Width: float64(v.w), Height: StatusHeight}})
	p := layout.Layout(doc, st, layout.Config{Width: float64(v.w), Height: StatusHeight, Fonts: v.fonts})
	v.status, v.statusText = paint.New(p), text
	return v.status
}
