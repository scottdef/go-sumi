// Package preview is the read-only second origin that the UI frames: the tree
// at "/", locked down by headers, recording which files each page loaded so a
// change to any of them can reload it.
package preview

import (
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"

	"sumi/internal/root"
	"sumi/internal/static"
)

// Param carries the UI's preview session id on the iframe's URL.
const Param = "_sumi"

// Bounds on what tracking may hold: the budget is 32 MiB for everything.
const (
	MaxSessions = 16
	MaxPaths    = 4096
)

type Preview struct {
	h    http.Handler
	root *root.Root
	addr string // 127.0.0.1:Q
	ui   string // http://127.0.0.1:P, the only origin md.js takes messages from
	csp  string

	mu    sync.Mutex
	sets  map[string][]string // session → paths loaded since its last page, in order
	order []string            // sessions, least recently reset first
}

// New serves r on addr ("127.0.0.1:Q"), frameable only by the UI origin
// ui ("http://127.0.0.1:P").
func New(r *root.Root, addr, ui string) *Preview {
	p := &Preview{
		root: r,
		addr: addr,
		ui:   ui,
		csp:  "frame-ancestors " + ui,
		sets: map[string][]string{},
	}
	p.h = static.Handler(r, addr, false)
	return p
}

func (p *Preview) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", p.csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "same-origin") // subresources tell us their page; nothing leaks out
	rec := &recorder{ResponseWriter: w, code: http.StatusOK, csp: p.csp}
	switch {
	case strings.HasPrefix(r.URL.Path, Assets):
		p.asset(rec, r)
		return // sumi's own files: never part of a page's loaded set
	case r.URL.Query().Has("render") && isMarkdown(r.URL.Path):
		p.markdown(rec, r)
	case r.URL.Query().Has(ConsoleParam):
		p.console(rec, r)
	default:
		p.h.ServeHTTP(rec, r)
	}
	if rec.code < 400 && (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Host == p.addr {
		p.track(r, rec.Header().Get("Content-Type"))
	}
}

// recorder notes the status, and keeps frame-ancestors in the CSP even when
// the inner handler sets its own (static's listings do).
type recorder struct {
	http.ResponseWriter
	code  int
	csp   string
	wrote bool
}

func (r *recorder) WriteHeader(c int) {
	if r.wrote {
		return
	}
	r.wrote, r.code = true, c
	h := r.Header()
	if got := h.Get("Content-Security-Policy"); got != r.csp {
		h.Set("Content-Security-Policy", got+"; "+r.csp)
	}
	r.ResponseWriter.WriteHeader(c)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.ResponseWriter.Write(b)
}

// Flush keeps streaming responses streaming through the wrapper.
func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// name is the tree-relative file a request was served from: a directory
// means its index.html.
func name(u *url.URL) string {
	p := strings.TrimPrefix(path.Clean("/"+u.Path), "/")
	if p == "" || strings.HasSuffix(u.Path, "/") {
		return path.Join(p, "index.html")
	}
	return p
}

func (p *Preview) track(r *http.Request, ctype string) {
	n := name(r.URL)
	sid := r.URL.Query().Get(Param)
	ref, _ := url.Parse(r.Referer())
	if sid == "" && ref != nil && ref.Host == p.addr {
		sid = ref.Query().Get(Param)
		if sid == "" {
			sid = p.owner(name(ref))
		}
	}
	if sid == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Header.Get("Sec-Fetch-Dest") == "iframe" && strings.HasPrefix(ctype, "text/html") {
		p.reset(sid, n) // a new page in this session's frame
		return
	}
	set, ok := p.sets[sid]
	if !ok || slices.Contains(set, n) || len(set) >= MaxPaths {
		return
	}
	p.sets[sid] = append(set, n)
}

// reset starts sid's set over with page; p.mu is held.
func (p *Preview) reset(sid, page string) {
	if i := slices.Index(p.order, sid); i >= 0 {
		p.order = slices.Delete(p.order, i, i+1)
	} else if len(p.order) >= MaxSessions {
		delete(p.sets, p.order[0])
		p.order = p.order[1:]
	}
	p.order = append(p.order, sid)
	p.sets[sid] = []string{page}
}

// owner is the most recent session whose set holds n.
func (p *Preview) owner(n string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.order) - 1; i >= 0; i-- {
		if slices.Contains(p.sets[p.order[i]], n) {
			return p.order[i]
		}
	}
	return ""
}

// Loaded returns a copy of what sid's current page loaded, page first.
func (p *Preview) Loaded(sid string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sets[sid])
}

// Sessions lists the sessions with a page, for an "everything changed" event.
func (p *Preview) Sessions() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.order)
}

// Affected returns the sessions whose current page loaded any of changed.
func (p *Preview) Affected(changed []string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, sid := range p.order {
		if slices.ContainsFunc(changed, func(c string) bool { return slices.Contains(p.sets[sid], c) }) {
			out = append(out, sid)
		}
	}
	return out
}
