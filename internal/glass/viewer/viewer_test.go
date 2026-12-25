package viewer

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sumi/internal/glass/font"
	"sumi/internal/glass/layout"
	"sumi/internal/glass/screen"
	"sumi/internal/root"
)

var (
	fontsOnce sync.Once
	fonts     layout.Fonts
)

func testFonts(t testing.TB) layout.Fonts {
	fontsOnce.Do(func() {
		set, err := font.Go()
		if err != nil {
			t.Fatal(err)
		}
		fonts = layout.GoFonts(set, font.NewCache(4<<20))
	})
	return fonts
}

// tree writes files (name → content) into a temp dir and opens it.
func tree(t *testing.T, files map[string]string) (string, *root.Root) {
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
	return dir, r
}

// fakeScreen keeps the composed frame and sends events from a channel.
type fakeScreen struct {
	mu     sync.Mutex
	img    *image.RGBA
	frames int
	events chan screen.Event
	flush  chan struct{}
}

func newFake(w, h int) *fakeScreen {
	return &fakeScreen{img: image.NewRGBA(image.Rect(0, 0, w, h)), events: make(chan screen.Event, 16), flush: make(chan struct{}, 100)}
}
func (f *fakeScreen) Size() (int, int) { return f.img.Rect.Dx(), f.img.Rect.Dy() }
func (f *fakeScreen) Draw(s *image.RGBA) error {
	f.mu.Lock()
	draw.Draw(f.img, s.Rect, s, s.Rect.Min, draw.Src)
	f.mu.Unlock()
	return nil
}
func (f *fakeScreen) Flush() error {
	f.mu.Lock()
	f.frames++
	f.mu.Unlock()
	f.flush <- struct{}{}
	return nil
}
func (f *fakeScreen) Events() <-chan screen.Event { return f.events }
func (f *fakeScreen) Close() error                { return nil }

func (f *fakeScreen) waitFrame(t *testing.T) {
	t.Helper()
	select {
	case <-f.flush:
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
}

func key(r rune) screen.Key { return screen.Key{Code: screen.Rune, R: r} }

func TestResolve(t *testing.T) {
	for _, c := range []struct {
		dir, href, want string
		ok              bool
	}{
		{".", "a.md", "a.md", true},
		{"docs", "b.md#x", "docs/b.md", true},
		{"docs", "../README.md", "README.md", true},
		{"docs", "/top.md", "top.md", true},
		{"docs", "../../../etc/passwd", "etc/passwd", true}, // clamped at the root, as a browser clamps at /
		{"docs", "sub/", "docs/sub", true},
		{"docs", "..", ".", true},
		{".", "https://example.com/", "", false},
		{".", "mailto:a@b", "", false},
		{".", "javascript:alert(1)", "", false},
		{".", "//evil/x", "", false},
		{".", `..\x`, "", false},
		{".", "#top", "", false},
		{".", "", "", false},
	} {
		got, ok := resolve(c.dir, c.href)
		if got != c.want || ok != c.ok {
			t.Errorf("resolve(%q, %q) = %q, %v; want %q, %v", c.dir, c.href, got, ok, c.want, c.ok)
		}
	}
}

func TestLoadKinds(t *testing.T) {
	_, r := tree(t, map[string]string{
		"README.md":       "# Top\n\nSee [docs](docs/) and [code](main.go).\n\n```go\nfunc main() {}\n```\n",
		"docs/guide.html": `<html><head><title>Guide</title><link rel=stylesheet href="s.css"></head><body><p class=x>hi</p></body></html>`,
		"docs/s.css":      `.x { color: red }`,
		"docs/notes.txt":  "plain <text> & more",
		"main.go":         "package main\n\nfunc main() {}\n",
		"bin.dat":         "\x00\x01\x02",
		"empty/.hidden":   "x",
	})
	fs := testFonts(t)
	v, err := New(r, fs, ".", 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	if v.Path() != "README.md" || v.Title() != "README.md" {
		t.Errorf("root opened %q titled %q, want README.md", v.Path(), v.Title())
	}
	if n := len(v.Page().Links); n != 2 {
		t.Errorf("%d links on README, want 2", n)
	}
	d, err := load(r, "docs/guide.html")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.sheets) != 1 || len(d.deps) != 2 || d.deps[1] != "docs/s.css" {
		t.Errorf("guide.html: %d sheets, deps %v", len(d.sheets), d.deps)
	}
	if err := v.open("docs/guide.html"); err != nil || v.Title() != "Guide" {
		t.Errorf("guide: %v, title %q", err, v.Title())
	}
	if err := v.open("docs"); err != nil {
		t.Fatal(err)
	}
	if got := hrefs(v.Page()); got != "../ guide.html notes.txt s.css" {
		t.Errorf("listing links %q", got)
	}
	if err := v.open("empty"); err != nil || hrefs(v.Page()) != "../" {
		t.Errorf("hidden files listed: %v %q", err, hrefs(v.Page()))
	}
	for _, p := range []string{"docs/notes.txt", "main.go"} {
		if err := v.open(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := v.open("bin.dat"); err == nil {
		t.Error("binary file opened")
	}
	if err := v.open("../x"); err == nil {
		t.Error("path outside the root opened")
	}
}

func hrefs(p *layout.Page) string {
	var s []string
	for _, l := range p.Links {
		s = append(s, l.Href)
	}
	return strings.Join(s, " ")
}

// TestKeys: scrolling stays within the page; links are followed and
// unwound; links leaving the root are refused.
func TestKeys(t *testing.T) {
	long := "# Long\n\n[next](b.md) [web](https://example.com/)\n\n" + strings.Repeat("A paragraph of text.\n\n", 200)
	_, r := tree(t, map[string]string{"a.md": long, "b.md": "# B\n\n[back to a](a.md)\n"})
	v, err := New(r, testFonts(t), "a.md", 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	max := v.maxScroll()
	if max < 2000 {
		t.Fatalf("page only %v tall", v.Page().Height)
	}
	steps := []struct {
		k    screen.Key
		want int
	}{
		{screen.Key{Code: screen.Down}, 48},
		{key('j'), 96},
		{key('k'), 48},
		{screen.Key{Code: screen.Up}, 0},
		{screen.Key{Code: screen.Up}, 0},
		{screen.Key{Code: screen.PgDn}, 480 - StatusHeight - 48},
		{screen.Key{Code: screen.PgUp}, 0},
		{screen.Key{Code: screen.End}, max},
		{screen.Key{Code: screen.PgDn}, max},
		{key('g'), 0},
		{key('G'), max},
		{screen.Key{Code: screen.Home}, 0},
	}
	for i, s := range steps {
		if v.Key(s.k) {
			t.Fatalf("step %d quit", i)
		}
		if v.Scroll() != s.want {
			t.Errorf("step %d (%+v): scroll %d, want %d", i, s.k, v.Scroll(), s.want)
		}
	}
	// Tab picks "next", Tab again "web"; Enter on web is refused.
	v.Key(screen.Key{Code: screen.Tab})
	v.Key(screen.Key{Code: screen.Tab})
	v.Key(screen.Key{Code: screen.Enter})
	if v.Path() != "a.md" || !strings.Contains(v.StatusText(), "outside the root") {
		t.Errorf("web link: at %q, status %q", v.Path(), v.StatusText())
	}
	v.Key(screen.Key{Code: screen.Backtab})
	if !strings.Contains(v.StatusText(), "b.md") {
		t.Errorf("Backtab: status %q", v.StatusText())
	}
	v.Key(screen.Key{Code: screen.PgDn})
	v.Key(screen.Key{Code: screen.Enter})
	if v.Path() != "b.md" || v.Scroll() != 0 {
		t.Fatalf("Enter: at %q scroll %d", v.Path(), v.Scroll())
	}
	v.Key(screen.Key{Code: screen.Backspace})
	if v.Path() != "a.md" || v.Scroll() != 480-StatusHeight-48 {
		t.Errorf("back: at %q scroll %d, want a.md at the old place", v.Path(), v.Scroll())
	}
	v.Key(screen.Key{Code: screen.Backspace})
	if !strings.Contains(v.StatusText(), "no page") {
		t.Errorf("back with no history: %q", v.StatusText())
	}
	// A click on the link follows it.
	v.Key(screen.Key{Code: screen.Home})
	l := v.Page().Links[0].Rects[0]
	v.Click(int(l.X+l.W/2), int(l.Y+l.H/2))
	if v.Path() != "b.md" {
		t.Errorf("click: at %q", v.Path())
	}
	for _, q := range []screen.Key{key('q'), {Code: screen.Ctrl, R: 'c'}, {Code: screen.Ctrl, R: 'q'}} {
		if !v.Key(q) {
			t.Errorf("%+v doesn't quit", q)
		}
	}
}

// TestResize keeps the same fraction of the page in view.
func TestResize(t *testing.T) {
	_, r := tree(t, map[string]string{"a.md": strings.Repeat("Words that wrap across the width of the page, again and again.\n\n", 300)})
	v, _ := New(r, testFonts(t), "a.md", 1000, 600)
	v.Key(screen.Key{Code: screen.End})
	h0 := v.Page().Height
	v.Resize(400, 600)
	if v.Page().Height <= h0 || v.Scroll() != v.maxScroll() {
		t.Errorf("narrower: height %v (was %v), scroll %d of %d", v.Page().Height, h0, v.Scroll(), v.maxScroll())
	}
	v.Resize(400, 300) // height only: no new layout
	if v.Scroll() != v.maxScroll() {
		t.Errorf("shorter: scroll %d of %d", v.Scroll(), v.maxScroll())
	}
}

// TestRunReloads: the loop draws, reloads on save keeping its place,
// and quits on q.
func TestRunReloads(t *testing.T) {
	dir, _ := tree(t, map[string]string{"a.md": "# One\n\n" + strings.Repeat("text\n\n", 100)})
	scr := newFake(320, 240)
	done := make(chan error, 1)
	go func() {
		done <- Run(Config{Dir: dir, Start: "a.md", Fonts: testFonts(t), Warn: os.Stderr, Watch: true}, scr)
	}()
	scr.waitFrame(t)
	scr.events <- screen.Event{Kind: screen.KeyPress, Key: screen.Key{Code: screen.PgDn}}
	scr.waitFrame(t)
	time.Sleep(100 * time.Millisecond) // the watch must be in place before the save
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("# Two\n\n"+strings.Repeat("more text\n\n", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	scr.waitFrame(t) // the reload
	scr.events <- screen.Event{Kind: screen.Resize, W: 300, H: 200}
	scr.waitFrame(t)
	scr.events <- screen.Event{Kind: screen.KeyPress, Key: key('q')}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("q didn't quit")
	}
	if scr.frames < 4 {
		t.Errorf("%d frames", scr.frames)
	}
}

// TestDraw renders sumi's TASKS.md at 800×600: the frame's
// background, the status bar's colour, and that text was drawn. It
// writes the frame to $GLASS_SHOT when that is set, for a human to look at.
func TestDraw(t *testing.T) {
	src, err := os.ReadFile("../../../docs/TASKS.md")
	if err != nil {
		t.Skip(err)
	}
	_, r := tree(t, map[string]string{"TASKS.md": string(src)})
	v, err := New(r, testFonts(t), "TASKS.md", 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	scr := newFake(800, 600)
	v.Key(screen.Key{Code: screen.Tab})
	if err := v.Draw(scr); err != nil {
		t.Fatal(err)
	}
	img := scr.img
	if c := img.RGBAAt(2, 2); c != (color.RGBA{0xff, 0xfe, 0xfb, 0xff}) {
		t.Errorf("page background %v", c)
	}
	if c := img.RGBAAt(799, 590); c != (color.RGBA{0x2d, 0x2b, 0x28, 0xff}) {
		t.Errorf("status bar %v", c)
	}
	ink, statusInk := 0, 0
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			c := img.RGBAAt(x, y)
			if y < 600-StatusHeight && c.R < 0x80 {
				ink++
			}
			if y >= 600-StatusHeight && c.R > 0xa0 {
				statusInk++
			}
		}
	}
	if ink < 5000 || statusInk < 300 {
		t.Errorf("%d dark pixels on the page, %d light in the status bar", ink, statusInk)
	}
	if out := os.Getenv("GLASS_SHOT"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, img)
		f.Close()
	}
}

func TestStartPath(t *testing.T) {
	for _, c := range []struct {
		arg         string
		dir         bool
		root, start string
	}{
		{"", false, ".", "."},
		{"docs", true, "docs", "."},
		{"docs/PLAN.md", false, "docs/", "PLAN.md"},
		{"README.md", false, ".", "README.md"},
	} {
		if r, s := StartPath(c.arg, c.dir); r != c.root || s != c.start {
			t.Errorf("StartPath(%q) = %q, %q", c.arg, r, s)
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	src, err := os.ReadFile("../../../docs/PLAN.md")
	if err != nil {
		b.Skip(err)
	}
	dir := b.TempDir()
	os.WriteFile(filepath.Join(dir, "PLAN.md"), src, 0o644)
	r, _ := root.Open(dir)
	defer r.Close()
	v, err := New(r, testFonts(b), "PLAN.md", 1920, 1080)
	if err != nil {
		b.Fatal(err)
	}
	scr := &nullScreen{}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v.Key(screen.Key{Code: screen.PgDn})
		v.Draw(scr)
	}
}

type nullScreen struct{}

func (nullScreen) Size() (int, int)            { return 1920, 1080 }
func (nullScreen) Draw(*image.RGBA) error      { return nil }
func (nullScreen) Flush() error                { return nil }
func (nullScreen) Events() <-chan screen.Event { return nil }
func (nullScreen) Close() error                { return nil }

// FuzzResolve: whatever a link says, resolve gives a clean path inside
// the root or refuses it.
func FuzzResolve(f *testing.F) {
	for _, s := range []string{"a.md", "../../x", "/abs", "http://x", "a/./b/../c", "..", "%2e%2e/x", "a\\b", "//h/x", "#f", "?q"} {
		f.Add("docs", s)
	}
	f.Fuzz(func(t *testing.T, dir, href string) {
		if d, ok := resolve(".", dir); ok {
			dir = d
		} else {
			dir = "."
		}
		p, ok := resolve(dir, href)
		if !ok {
			return
		}
		if _, err := root.Clean(p); err != nil && p != "." {
			t.Fatalf("resolve(%q, %q) = %q, which root refuses: %v", dir, href, p, err)
		}
		if strings.HasPrefix(p, "/") || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
			t.Fatalf("resolve(%q, %q) = %q leaves the root", dir, href, p)
		}
	})
}
