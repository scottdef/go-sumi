// Package viewer is glass's document viewer: it loads Markdown, HTML and
// text from a root, lays them out, and answers keys and clicks on any
// screen.
package viewer

import (
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"sumi/internal/glass/css"
	ghtml "sumi/internal/glass/html"
	"sumi/internal/hl"
	"sumi/internal/md"
	"sumi/internal/root"
)

// docCSS styles the pages glass makes itself: Markdown, listings, text.
// HTML documents bring their own styles.
const docCSS = `
body { margin: 0; background: #fffefb; color: #1d1c1a; font-size: 16px; line-height: 1.5 }
main { max-width: 860px; margin: 0 auto; padding: 20px 24px 40px }
a { color: #2b5797 }
h1, h2 { border-bottom: 1px solid #e2ded6; padding-bottom: 3px }
h1, h2, h3, h4 { line-height: 1.25; margin: 22px 0 8px }
img { max-width: 100% }
code, pre { font-family: monospace; font-size: 14px; background: #f3f1ec }
code { padding: 1px 4px }
pre { padding: 10px 14px; line-height: 1.45; white-space: pre-wrap } /* no sideways scrolling here */
pre code { padding: 0; background: transparent }
blockquote { margin: 14px 0; padding: 0 14px; color: #6f6b63; border-left: 3px solid #e2ded6 }
table { border-collapse: collapse; margin: 10px 0 }
th, td { border: 1px solid #e2ded6; padding: 4px 10px }
hr { border: 0; border-top: 1px solid #e2ded6 }
.k { color: #8e3b9e } .s { color: #2f7d32 } .c { color: #8a857b; font-style: italic } .n { color: #b35c00 }
.listing li { list-style: none; margin: 2px 0 }
.dim { color: #8a857b }
`

var docSheet = css.ParseSheet(docCSS)

// Caps on what one page may read.
const (
	MaxDoc   = 4 << 20 // a document
	MaxSheet = css.MaxSheetBytes
)

// doc is a parsed page and what it needs from the root.
type doc struct {
	path   string // root-relative, slash; "." for the root
	dir    string // what relative links resolve against
	tree   *ghtml.Node
	sheets []*css.Sheet
	deps   []string // files whose change means reload: the page, its stylesheets
}

var errNotDoc = errors.New("not a document glass shows")

// resolve turns href, relative to the directory dir, into a root path, or
// reports false for anything that leaves the root: a scheme, a network
// path, a backslash.
func resolve(dir, href string) (string, bool) {
	if i := strings.IndexAny(href, "?#"); i >= 0 {
		href = href[:i]
	}
	if href == "" || strings.Contains(href, "\\") || strings.HasPrefix(href, "//") {
		return "", false
	}
	if i := strings.IndexByte(href, ':'); i >= 0 && !strings.ContainsRune(href[:i], '/') {
		return "", false // http:, mailto:, javascript:, data:
	}
	p := href
	if !strings.HasPrefix(p, "/") {
		p = path.Join("/"+dir, p)
	}
	p = strings.TrimPrefix(path.Clean(p), "/")
	if p == "" {
		return ".", true
	}
	// root.Clean is the rule every file operation obeys; a name it
	// refuses (NUL, a reserved Windows name) is no link to follow.
	if _, err := root.Clean(p); err != nil {
		return "", false
	}
	return p, true
}

// load reads p from r and parses it into a page.
func load(r *root.Root, p string) (*doc, error) {
	fi, err := r.Stat(p)
	if err != nil {
		return nil, err
	}
	d := &doc{path: p, dir: path.Dir(p), deps: []string{p}}
	if fi.IsDir() {
		d.dir = p
		for _, idx := range []string{"index.html", "index.md", "README.md", "readme.md"} {
			q := path.Join(p, idx)
			if st, err := r.Stat(q); err == nil && st.Mode().IsRegular() {
				return load(r, q)
			}
		}
		src, err := listing(r, p)
		if err != nil {
			return nil, err
		}
		d.tree, err = ghtml.ParseLimits(strings.NewReader(src), ghtml.DefaultLimits)
		d.sheets = []*css.Sheet{docSheet}
		return d, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", p, errNotDoc)
	}
	f, err := r.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lim := io.LimitReader(f, MaxDoc)
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".html", ".htm", ".xhtml":
		d.tree, err = ghtml.ParseLimits(lim, ghtml.DefaultLimits)
		if err != nil {
			return nil, err
		}
		d.sheets = css.DocumentSheets(d.tree, func(href string) (string, bool) {
			q, ok := resolve(d.dir, href)
			if !ok {
				return "", false
			}
			s, err := readText(r, q, MaxSheet)
			if err != nil {
				return "", false
			}
			d.deps = append(d.deps, q)
			return s, true
		})
		return d, nil
	case ".md", ".markdown", ".mdown":
		// md streams into the HTML parser: the page is never in memory as
		// a string.
		pr, pw := io.Pipe()
		go func() {
			io.WriteString(pw, "<main>")
			err := md.Render(pw, f, md.Options{Highlight: highlight})
			io.WriteString(pw, "</main>")
			pw.CloseWithError(err)
		}()
		d.tree, err = ghtml.ParseLimits(pr, ghtml.DefaultLimits)
		pr.Close()
		d.sheets = []*css.Sheet{docSheet}
		return d, err
	case ".png", ".jpg", ".jpeg", ".gif":
		src := "<main><p class=dim>" + html.EscapeString(p) + "</p><img src=\"" + html.EscapeString(path.Base(p)) + "\"></main>"
		d.tree, err = ghtml.ParseLimits(strings.NewReader(src), ghtml.DefaultLimits)
		d.sheets = []*css.Sheet{docSheet}
		return d, err
	}
	// Anything else that is text shows as text, highlighted when hl
	// knows the language.
	b, err := io.ReadAll(lim)
	if err != nil {
		return nil, err
	}
	if slices.Contains(b[:min(len(b), 8000)], 0) {
		return nil, fmt.Errorf("%s: %w (binary)", p, errNotDoc)
	}
	body := html.EscapeString(string(b))
	if lang := hl.Lang(path.Base(p)); lang != "" && hl.Known(lang) {
		body = hl.String(lang, string(b))
	}
	src := "<main><p class=dim>" + html.EscapeString(p) + "</p><pre>" + body + "</pre></main>"
	d.tree, err = ghtml.ParseLimits(strings.NewReader(src), ghtml.DefaultLimits)
	d.sheets = []*css.Sheet{docSheet}
	return d, err
}

func highlight(lang, code string) (string, bool) {
	if !hl.Known(lang) {
		return "", false
	}
	return hl.String(lang, code), true
}

func readText(r *root.Root, p string, max int64) (string, error) {
	f, err := r.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max))
	return string(b), err
}

// MaxListing caps a directory listing's entries.
const MaxListing = 2000

// listing is a directory as a page of links.
func listing(r *root.Root, p string) (string, error) {
	ents, err := r.ReadDir(p)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	title := p
	if p == "." {
		title = "/"
	}
	fmt.Fprintf(&b, "<title>%s</title><main><h1>%s</h1><ul class=listing>", html.EscapeString(title), html.EscapeString(title))
	if p != "." {
		b.WriteString(`<li><a href="../">../</a></li>`)
	}
	for i, e := range ents {
		if i == MaxListing {
			fmt.Fprintf(&b, "<li class=dim>… %d more</li>", len(ents)-MaxListing)
			break
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		href := name
		if e.IsDir() || e.Type()&fs.ModeDir != 0 {
			href += "/"
			name += "/"
		}
		fmt.Fprintf(&b, `<li><a href="%s">%s</a></li>`, html.EscapeString(href), html.EscapeString(name))
	}
	b.WriteString("</ul></main>")
	return b.String(), nil
}
