package preview

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"sumi/internal/hl"
	"sumi/internal/md"
	"sumi/internal/mimetab"
	"sumi/internal/root"
	"sumi/internal/static"
)

// Assets is where the preview serves its own files. A dot directory can't
// shadow anything in the tree: dotfiles are never served from it.
const Assets = "/.sumi/"

//go:embed md.css md.js console.js
var assetFS embed.FS

var assets = func() map[string][2]string {
	m := map[string][2]string{}
	for _, n := range []string{"md.css", "md.js", "console.js"} {
		b, err := assetFS.ReadFile(n)
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(b)
		m[n] = [2]string{string(b), `"` + hex.EncodeToString(sum[:8]) + `"`}
	}
	return m
}()

// The page around a rendered Markdown file is split in two so the body can
// stream from md.Render between them.
var page = template.Must(template.New("head").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<link rel="stylesheet" href="{{.Assets}}md.css">
<script src="{{.Assets}}md.js" data-ui="{{.UI}}" defer></script>
</head>
<body class="sumi-md">
<main>
{{define "tail"}}</main>
</body>
</html>
{{end}}`))

func isMarkdown(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

func highlight(lang, code string) (string, bool) {
	if !hl.Known(lang) {
		return "", false
	}
	return hl.String(lang, code), true
}

// allowed applies the origin's rules to the handlers that bypass static.
func (p *Preview) allowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "read-only", http.StatusMethodNotAllowed)
		return false
	}
	if r.Host != p.addr {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

func (p *Preview) asset(w http.ResponseWriter, r *http.Request) {
	if !p.allowed(w, r) {
		return
	}
	n := strings.TrimPrefix(r.URL.Path, Assets)
	a, ok := assets[n]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimetab.TypeOf(n))
	w.Header().Set("ETag", a[1])
	http.ServeContent(w, r, n, time.Time{}, strings.NewReader(a[0]))
}

// markdown serves GET /<file>.md?render: the file rendered with data-line
// on every block, for scroll sync, and fenced code highlighted.
func (p *Preview) markdown(w http.ResponseWriter, r *http.Request) {
	if !p.allowed(w, r) {
		return
	}
	name, err := root.Clean(strings.TrimPrefix(path.Clean(r.URL.Path), "/"))
	if err != nil {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	if static.Hidden(name) {
		http.NotFound(w, r)
		return
	}
	f, err := p.root.Open(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.NotFound(w, r)
		return
	case err != nil:
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	var head bytes.Buffer
	page.Execute(&head, struct{ Title, Assets, UI string }{path.Base(name), Assets, p.ui})
	w.Write(head.Bytes())
	if err := md.Render(w, f, md.Options{Lines: true, Highlight: highlight}); err != nil {
		template.HTMLEscape(w, []byte(err.Error()))
	}
	page.ExecuteTemplate(w, "tail", nil)
}
