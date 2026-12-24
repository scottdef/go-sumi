// Package root confines every file operation to one directory tree.
// It wraps os.Root (Go 1.24) and fills the gaps 1.24 leaves.
package root

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Root struct {
	r   *os.Root
	dir string // absolute, symlinks resolved; used only by the go1.24 rename shim
}

func Open(dir string) (*Root, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &Root{r: r, dir: abs}, nil
}

func (t *Root) FS() fs.FS    { return t.r.FS() }
func (t *Root) Close() error { return t.r.Close() }

// Clean turns a slash path from the UI into a Root-relative name.
func Clean(p string) (string, error) {
	p = path.Clean("/" + p)[1:]
	if p == "" {
		return ".", nil
	}
	// fs.ValidPath accepts '\\'; Windows would treat it as a separator.
	if !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00") {
		return "", fs.ErrInvalid
	}
	return p, nil
}

// MkdirAll: os.Root has Mkdir in 1.24, MkdirAll only from 1.25.
func (t *Root) MkdirAll(p string, perm fs.FileMode) error {
	p, err := Clean(p)
	if err != nil || p == "." {
		return err
	}
	cur := ""
	for _, el := range strings.Split(p, "/") {
		cur = path.Join(cur, el)
		if err := t.r.Mkdir(cur, perm); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// WriteFrom saves atomically and streams: n bytes from r go into a temp
// file beside the target, fsync, rename. Memory stays flat at any size.
func (t *Root) WriteFrom(p string, r io.Reader, n int64, perm fs.FileMode) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	tmp := path.Join(path.Dir(p), "."+path.Base(p)+".sumi~")
	f, err := t.r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, r, n)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.r.Remove(tmp)
		return err
	}
	return t.rename(tmp, p)
}

// Rename moves within the tree.
func (t *Root) Rename(from, to string) error {
	from, err := Clean(from)
	if err != nil {
		return err
	}
	if to, err = Clean(to); err != nil {
		return err
	}
	return t.rename(from, to)
}
