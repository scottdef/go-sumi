package root

import (
	"errors"
	"io/fs"
	"os"
	"sync"
)

// Open opens p for reading through the Root.
func (t *Root) Open(p string) (*os.File, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	return t.r.Open(p)
}

// Stat follows symlinks, but only ones that stay inside the tree.
func (t *Root) Stat(p string) (fs.FileInfo, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	return t.r.Stat(p)
}

// Lstat describes a symlink itself.
func (t *Root) Lstat(p string) (fs.FileInfo, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	return t.r.Lstat(p)
}

// ReadDir lists p, sorted by name. Entries describe symlinks, not targets.
func (t *Root) ReadDir(p string) ([]fs.DirEntry, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	return fs.ReadDir(t.r.FS(), p)
}

var escape = sync.OnceValue(func() error {
	// os keeps its "path escapes from parent" error unexported; catch it once.
	r, err := os.OpenRoot(os.TempDir())
	if err != nil {
		return nil
	}
	defer r.Close()
	_, err = r.Open("..")
	return errors.Unwrap(err)
})

// IsEscape reports whether err is os.Root refusing a path or symlink that
// leads out of the tree.
func IsEscape(err error) bool {
	e := escape()
	return e != nil && errors.Is(err, e)
}

// Dir is the tree's absolute directory, symlinks resolved. It is only for
// OS facilities that take a path and never read or write through it (file
// watchers); every file operation still goes through Root.
func (t *Root) Dir() string { return t.dir }
