//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package watch

import (
	"errors"
	"io"

	"sumi/internal/root"
)

// Plan 9 and the rest have no change notification sumi uses: New polls.
func native(*root.Root, io.Writer) (Watcher, error) {
	return nil, errors.New("no change notification on this system")
}
