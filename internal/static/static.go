// Package static is `sumi serve`: a read-only web server for one tree.
package static

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"sumi/internal/mimetab"
	"sumi/internal/root"
	"sumi/internal/server"
)

// listCSP: a listing is markup and one inline stylesheet, nothing else.
const listCSP = "default-src 'none'; style-src 'unsafe-inline'"

var listing = template.Must(template.New("ls").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Index of {{.Path}}</title>
<style>body{font:14px/1.5 ui-monospace,monospace;margin:2em}a{text-decoration:none}td{padding:0 1.5em 0 0}.n{text-align:right}</style>
</head><body>
<h1>Index of {{.Path}}</h1>
<table>
{{- if .Up}}
<tr><td><a href="../">../</a></td><td></td><td></td></tr>
{{- end}}
{{- range .Entries}}
<tr><td><a href="{{.Href}}">{{.Name}}{{if .Dir}}/{{end}}</a></td><td class="n">{{if not .Dir}}{{.Size}}{{end}}</td><td>{{.Mtime}}</td></tr>
{{- end}}
</table>
</body></html>
`))

type entry struct {
	Name, Href, Mtime string
	Size              int64
	Dir               bool
}

// hidden: dotfiles (.git, .env, .sumi-trash) are not served, because serve
// is the one command that may face the LAN. .well-known is the exception.
func hidden(name string) bool {
	for _, el := range strings.Split(name, "/") {
		if strings.HasPrefix(el, ".") && el != "." && el != ".well-known" {
			return true
		}
	}
	return false
}

// Loopback reports whether addr binds only to this machine.
func Loopback(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Handler serves r read-only. When addr is loopback, Host must equal it
// literally (DNS rebinding); on a LAN address any Host is fine.
func Handler(r *root.Root, addr string, spa bool) http.Handler {
	files := http.FileServerFS(r.FS())
	checkHost := Loopback(addr)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		if checkHost && req.Host != addr {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		name, err := root.Clean(strings.TrimPrefix(path.Clean(req.URL.Path), "/"))
		if err != nil {
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		if hidden(name) {
			http.NotFound(w, req)
			return
		}
		fi, err := r.Stat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist) && spa:
			serveFile(w, req, r, "index.html")
			return
		case root.IsEscape(err):
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		case err != nil:
			files.ServeHTTP(w, req) // its own 404 or 403
			return
		case fi.IsDir():
			if _, err := r.Stat(path.Join(name, "index.html")); err == nil || !strings.HasSuffix(req.URL.Path, "/") {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				files.ServeHTTP(w, req) // index.html, or the redirect to dir/
				return
			}
			list(w, req, r, name)
			return
		}
		w.Header().Set("Content-Type", mimetab.TypeOf(name))
		files.ServeHTTP(w, req)
	})
}

func serveFile(w http.ResponseWriter, req *http.Request, r *root.Root, name string) {
	f, err := r.Open(name)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", mimetab.TypeOf(name))
	http.ServeContent(w, req, name, fi.ModTime(), f)
}

func list(w http.ResponseWriter, req *http.Request, r *root.Root, name string) {
	es, err := r.ReadDir(name)
	if err != nil {
		http.Error(w, "cannot list", http.StatusForbidden)
		return
	}
	data := struct {
		Path    string
		Up      bool
		Entries []entry
	}{Path: "/" + strings.TrimPrefix(name+"/", "./"), Up: name != "."}
	for _, e := range es {
		if hidden(e.Name()) {
			continue
		}
		fi, err := r.Stat(path.Join(name, e.Name())) // follow links, inside the tree only
		if err != nil {
			continue
		}
		href := "./" + url.PathEscape(e.Name()) // "./" so a name like "javascript:x" stays a path
		if fi.IsDir() {
			href += "/"
		}
		data.Entries = append(data.Entries, entry{e.Name(), href, fi.ModTime().UTC().Format("2006-01-02 15:04"), fi.Size(), fi.IsDir()})
	}
	var b bytes.Buffer
	if err := listing.Execute(&b, data); err != nil {
		http.Error(w, "listing failed", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", listCSP)
	h.Set("Cache-Control", "no-cache")
	if req.Method != http.MethodHead {
		w.Write(b.Bytes())
	}
}

type Config struct {
	Dir  string
	Addr string // default 127.0.0.1:8080; anything else only because the user asked
	SPA  bool
	Out  io.Writer
}

// Run serves until ctx ends, then shuts down within two seconds.
func Run(ctx context.Context, c Config) error {
	r, err := root.Open(c.Dir)
	if err != nil {
		return fmt.Errorf("static: %w", err)
	}
	defer r.Close()
	ln, err := net.Listen("tcp", c.Addr)
	if err != nil {
		return fmt.Errorf("static: %w", err)
	}
	addr := ln.Addr().String()
	if Loopback(c.Addr) {
		addr = c.Addr // the literal the Host check compares against
		if strings.HasSuffix(addr, ":0") {
			addr = ln.Addr().String()
		}
	}
	srv := server.New(Handler(r, addr, c.SPA))
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	fmt.Fprintf(c.Out, "sumi serve: %s read-only at http://%s/\n", c.Dir, addr)
	if !Loopback(c.Addr) {
		fmt.Fprintf(c.Out, "sumi serve: listening beyond loopback (%s): anyone who can reach this machine can read the tree\n", ln.Addr())
	}
	select {
	case err := <-errc:
		return fmt.Errorf("static: %w", err)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	srv.Shutdown(sctx)
	srv.Close()
	return nil
}
