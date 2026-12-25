// Package ui serves the workbench page and its two assets, embedded.
package ui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"time"

	"sumi/internal/mimetab"
)

//go:embed index.html sumi.js sumi.css
var files embed.FS

// csp keeps the UI to its own scripts and styles; the only frame it may
// hold is the preview origin.
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// CSP is the UI page's policy when preview is its preview origin
// ("http://127.0.0.1:Q"). It may frame that origin, and its own (the
// Network pane at /net); with no preview, frames fall back to 'self'.
func CSP(preview string) string {
	if preview == "" {
		return csp
	}
	return csp + "; frame-src 'self' " + preview
}

type asset struct {
	body []byte
	etag string
}

var assets = func() map[string]asset {
	m := map[string]asset{}
	for _, name := range []string{"index.html", "sumi.js", "sumi.css"} {
		b, err := files.ReadFile(name)
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(b)
		m[name] = asset{b, `"` + hex.EncodeToString(sum[:8]) + `"`}
	}
	return m
}()

// Handler serves GET and HEAD for /, /sumi.js and /sumi.css. Mount it
// behind guard.Wrap like every other UI route.
func Handler(preview string) http.Handler {
	policy := CSP(preview)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := map[string]string{"/": "index.html", "/sumi.js": "sumi.js", "/sumi.css": "sumi.css"}[r.URL.Path]
		if name == "" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		a := assets[name]
		h := w.Header()
		h.Set("Content-Type", mimetab.TypeOf(name))
		h.Set("ETag", a.etag)
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if name == "index.html" {
			h.Set("Content-Security-Policy", policy)
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.body))
	})
}
