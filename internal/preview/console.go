package preview

import (
	"bufio"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"sumi/internal/root"
	"sumi/internal/static"
)

// ConsoleParam asks for the console bridge: ?sumi-console on an HTML page.
const ConsoleParam = "sumi-console"

// Window is how much of a page is held to find where the script goes; the
// rest streams. A <head> beyond it is not found, and the script goes first.
const Window = 64 << 10

var (
	reHead    = regexp.MustCompile(`(?i)<head(?:\s[^>]*)?>`)
	reHTML    = regexp.MustCompile(`(?i)<html(?:\s[^>]*)?>`)
	reDoctype = regexp.MustCompile(`(?i)^\s*<!doctype[^>]*>`)
)

// injectAt is where the bridge's script goes in a page that starts with b:
// just after <head>; without one, after <html>, else after the doctype, else
// at the start (after a BOM, which must stay first). A script there runs
// before the page's own, and the parser opens the implied <head> for it.
func injectAt(b []byte) int {
	for _, re := range []*regexp.Regexp{reHead, reHTML, reDoctype} {
		if loc := re.FindIndex(b); loc != nil {
			return loc[1]
		}
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return 3
	}
	return 0
}

func isHTML(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm":
		return true
	}
	return false
}

// console serves an HTML page with the bridge injected. Anything it can't
// serve as a regular HTML file goes to static as usual, without the bridge.
func (p *Preview) console(w http.ResponseWriter, r *http.Request) {
	if !p.allowed(w, r) {
		return
	}
	name, err := root.Clean(strings.TrimPrefix(path.Clean(r.URL.Path), "/"))
	if err != nil || static.Hidden(name) {
		p.h.ServeHTTP(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/") {
		name = path.Join(name, "index.html")
	}
	f, err := p.root.Open(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || !isHTML(name) {
			p.h.ServeHTTP(w, r)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || !isHTML(name) {
		p.h.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	br := bufio.NewReaderSize(f, Window)
	head, _ := br.Peek(Window)
	at := injectAt(head)
	w.Write(head[:at])
	io.WriteString(w, `<script src="`+Assets+`console.js" data-ui="`+template.HTMLEscapeString(p.ui)+`"></script>`)
	br.Discard(at)
	io.Copy(w, br)
}
