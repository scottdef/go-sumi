//go:build !go1.25

package root

import (
	"errors"
	"os"
	"path"
	"path/filepath"
)

// rename: os.Root has no Rename before go1.25. Check both parent dirs
// through the Root (it refuses any symlink that escapes), then rename by
// OS path. Residual risk: a symlink swapped in between check and rename.
func (t *Root) rename(from, to string) error {
	for _, d := range []string{path.Dir(from), path.Dir(to)} {
		fi, err := t.r.Stat(d)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return errors.New("root: parent is not a directory: " + d)
		}
	}
	return os.Rename(
		filepath.Join(t.dir, filepath.FromSlash(from)),
		filepath.Join(t.dir, filepath.FromSlash(to)))
}
