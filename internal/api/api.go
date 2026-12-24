// Package api is the UI origin's file API: list, read, save, move, mkdir and
// trash, all through internal/root. Mount it behind guard.Wrap.
package api

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"sumi/internal/mimetab"
	"sumi/internal/root"
)

// HexMax is how much of a binary file the hex view shows.
const HexMax = 64 << 10

// MaxBody caps a save (PLAN §5.2). The UI opens files above 4 MiB read-only.
const MaxBody = 16 << 20

// Trash is where POST /api/trash moves things; delete is never permanent.
const Trash = ".sumi-trash"

type API struct {
	Root    *root.Root
	RO      bool  // -ro: every write is a 403
	MaxBody int64 // 0 means MaxBody
	now     func() time.Time
}

// Handler routes the API. Paths come from the URL or the form and are
// cleaned by root, never joined onto a host path here.
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/ls", a.ls)
	m.HandleFunc("GET /api/hex", a.hex)
	m.HandleFunc("GET /f/{p...}", a.get)
	m.HandleFunc("HEAD /f/{p...}", a.get)
	m.HandleFunc("PUT /f/{p...}", a.write(a.put))
	m.HandleFunc("POST /api/mv", a.write(a.mv))
	m.HandleFunc("POST /api/mkdir", a.write(a.mkdir))
	m.HandleFunc("POST /api/trash", a.write(a.trash))
	return m
}

func (a *API) write(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.RO {
			http.Error(w, "read-only (-ro)", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// fail maps a root or os error to a status. The message never includes a
// host path: os errors name the Root-relative path only.
func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, fs.ErrInvalid):
		code = http.StatusBadRequest
	case root.IsEscape(err), errors.Is(err, fs.ErrPermission):
		code = http.StatusForbidden
	case errors.Is(err, fs.ErrNotExist):
		code = http.StatusNotFound
	case errors.Is(err, fs.ErrExist):
		code = http.StatusConflict
	}
	msg := http.StatusText(code)
	if code != http.StatusInternalServerError {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			msg = pe.Err.Error() + ": " + pe.Path
		} else {
			msg = err.Error()
		}
	}
	http.Error(w, msg, code)
}

// ETag is "<size>-<mtime-ns>": cheap, and changes on every save.
func ETag(fi fs.FileInfo) string {
	return `"` + strconv.FormatInt(fi.Size(), 10) + "-" + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + `"`
}

type entry struct {
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Name  string `json:"name"`
}

func kind(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "d"
	case m&fs.ModeSymlink != 0:
		return "l"
	case m.IsRegular():
		return "f"
	}
	return "o" // device, socket, pipe: listed, never opened
}

// quoteName keeps one entry per line and the four fields splittable.
func quoteName(n string) string {
	if strings.HasPrefix(n, `"`) || strings.ContainsFunc(n, func(r rune) bool { return r == ' ' || !unicode.IsPrint(r) }) {
		return strconv.Quote(n)
	}
	return n
}

func (a *API) ls(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	if fi, err := a.Root.Stat(p); err != nil {
		fail(w, err)
		return
	} else if !fi.IsDir() {
		http.Error(w, "not a directory: "+p, http.StatusBadRequest)
		return
	}
	es, err := a.Root.ReadDir(p)
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]entry, 0, len(es))
	for _, e := range es {
		fi, err := e.Info()
		if err != nil {
			continue // removed while listing
		}
		out = append(out, entry{kind(fi.Mode()), fi.Size(), fi.ModTime().UnixNano(), e.Name()})
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("json") == "1" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, e := range out {
		fmt.Fprintf(w, "%s %d %d %s\n", e.Type, e.Size, e.Mtime, quoteName(e.Name))
	}
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	p := r.PathValue("p")
	f, err := a.Root.Open(p)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		fail(w, err)
		return
	}
	if !fi.Mode().IsRegular() {
		http.Error(w, "not a regular file: "+p, http.StatusBadRequest)
		return
	}
	h := w.Header()
	h.Set("ETag", ETag(fi))
	h.Set("Content-Type", mimetab.TypeOf(p))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache") // revalidate: the editor must see disk changes
	http.ServeContent(w, r, path.Base(p), fi.ModTime(), f)
}

// hex streams a hexdump -C style view of the first HexMax bytes of p.
func (a *API) hex(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	f, err := a.Root.Open(p)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		fail(w, err)
		return
	} else if !fi.Mode().IsRegular() {
		http.Error(w, "not a regular file: "+p, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	d := hex.Dumper(w)
	io.Copy(d, io.LimitReader(f, HexMax))
	d.Close()
}

// put saves the body over p. If-Match must name the current ETag; a new
// file needs If-None-Match: * instead, since there is no ETag to match.
func (a *API) put(w http.ResponseWriter, r *http.Request) {
	p := r.PathValue("p")
	if strings.HasPrefix(p, Trash+"/") || p == Trash {
		http.Error(w, "the trash is read-only", http.StatusForbidden)
		return
	}
	match, create := r.Header.Get("If-Match"), r.Header.Get("If-None-Match") == "*"
	if match == "" && !create {
		http.Error(w, "If-Match required", http.StatusPreconditionRequired)
		return
	}
	limit := a.MaxBody
	if limit <= 0 {
		limit = MaxBody
	}
	if r.ContentLength > limit {
		http.Error(w, "body over "+strconv.FormatInt(limit>>20, 10)+" MiB", http.StatusRequestEntityTooLarge)
		return
	}
	perm := fs.FileMode(0o644)
	switch fi, err := a.Root.Stat(p); {
	case err == nil && fi.IsDir():
		http.Error(w, "is a directory: "+p, http.StatusConflict)
		return
	case err == nil && (create || match != ETag(fi)):
		w.Header().Set("ETag", ETag(fi))
		http.Error(w, "changed on disk", http.StatusPreconditionFailed)
		return
	case err == nil:
		perm = fi.Mode().Perm()
	case !errors.Is(err, fs.ErrNotExist):
		fail(w, err)
		return
	case !create:
		http.Error(w, "no such file; send If-None-Match: * to create it", http.StatusPreconditionFailed)
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, limit)
	n := r.ContentLength
	if strings.HasSuffix(p, ".go") {
		var formatted bool
		var err error
		if body, n, formatted, err = gofmt(body, n); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				http.Error(w, "body over "+strconv.FormatInt(limit>>20, 10)+" MiB", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "reading body: "+err.Error(), http.StatusBadRequest)
			return
		}
		if formatted {
			w.Header().Set("X-Sumi-Gofmt", "1") // the UI reloads what it saved
		}
	}
	if err := a.Root.WriteFrom(p, body, n, perm); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "body over "+strconv.FormatInt(limit>>20, 10)+" MiB", http.StatusRequestEntityTooLarge)
			return
		}
		fail(w, err)
		return
	}
	fi, err := a.Root.Stat(p)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("ETag", ETag(fi))
	if create {
		w.WriteHeader(http.StatusCreated)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MaxGofmt is the largest Go file formatted on save. go/format needs the
// whole source in memory, so anything bigger is saved as sent.
const MaxGofmt = 1 << 20

// gofmt buffers up to MaxGofmt bytes of body and, if that is all of it and
// it parses, returns the formatted source. Otherwise the bytes read so far
// are stitched back in front of the rest, unchanged.
func gofmt(body io.Reader, n int64) (io.Reader, int64, bool, error) {
	if n > MaxGofmt {
		return body, n, false, nil
	}
	src, err := io.ReadAll(io.LimitReader(body, MaxGofmt+1))
	if err != nil {
		return nil, 0, false, err
	}
	if len(src) > MaxGofmt {
		return io.MultiReader(bytes.NewReader(src), body), n, false, nil
	}
	out, err := format.Source(src)
	if err != nil || bytes.Equal(out, src) {
		return bytes.NewReader(src), int64(len(src)), false, nil // doesn't parse: saved as typed
	}
	return bytes.NewReader(out), int64(len(out)), true, nil
}

// ErrRO is returned by every write under -ro.
var ErrRO = fmt.Errorf("read-only: %w", fs.ErrPermission)

func badPath(what string) error { return fmt.Errorf("bad %s: %w", what, fs.ErrInvalid) }

// Move renames from to to, refusing to replace an existing to.
func (a *API) Move(from, to string) error {
	if a.RO {
		return ErrRO
	}
	if from == "" || to == "" {
		return badPath("from or to")
	}
	if c, err := root.Clean(from); err != nil || c == "." {
		return badPath("from")
	}
	if _, err := a.Root.Lstat(to); err == nil {
		return &fs.PathError{Op: "move", Path: to, Err: fs.ErrExist} // os.Rename would replace it
	}
	return a.Root.Rename(from, to)
}

// Mkdir makes p and its parents.
func (a *API) Mkdir(p string) error {
	if a.RO {
		return ErrRO
	}
	if c, err := root.Clean(p); err != nil || c == "." {
		return badPath("p")
	}
	return a.Root.MkdirAll(p, 0o755)
}

// Create makes an empty file p, which must not exist.
func (a *API) Create(p string) error {
	if a.RO {
		return ErrRO
	}
	c, err := root.Clean(p)
	if err != nil || c == "." || c == Trash || strings.HasPrefix(c, Trash+"/") {
		return badPath("p")
	}
	if _, err := a.Root.Lstat(c); err == nil {
		return &fs.PathError{Op: "create", Path: c, Err: fs.ErrExist}
	}
	return a.Root.WriteFrom(c, strings.NewReader(""), 0, 0o644)
}

// Trash moves p to .sumi-trash/<unix-ns>-<base>, so a delete can be
// undone, and returns where it went.
func (a *API) Trash(p string) (string, error) {
	if a.RO {
		return "", ErrRO
	}
	p, err := root.Clean(p)
	if err != nil || p == "." || p == Trash || strings.HasPrefix(p, Trash+"/") {
		return "", badPath("p")
	}
	if _, err := a.Root.Lstat(p); err != nil {
		return "", err
	}
	if err := a.Root.MkdirAll(Trash, 0o755); err != nil {
		return "", err
	}
	now := time.Now
	if a.now != nil {
		now = a.now
	}
	to := Trash + "/" + strconv.FormatInt(now().UnixNano(), 10) + "-" + path.Base(p)
	return to, a.Root.Rename(p, to)
}

func (a *API) mv(w http.ResponseWriter, r *http.Request) {
	if err := a.Move(r.FormValue("from"), r.FormValue("to")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) mkdir(w http.ResponseWriter, r *http.Request) {
	if err := a.Mkdir(r.FormValue("p")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *API) trash(w http.ResponseWriter, r *http.Request) {
	to, err := a.Trash(r.FormValue("p"))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, to+"\n")
}
