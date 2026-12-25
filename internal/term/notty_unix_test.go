//go:build unix

package term

import (
	"errors"
	"os"
	"testing"
)

// /dev/null is a character device but not a terminal: only the termios
// ioctl tells them apart, as isatty(3) does.
func TestOpenDevNull(t *testing.T) {
	f, err := os.OpenFile("/dev/null", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if _, err := Open(f, f); !errors.Is(err, ErrNotTerminal) {
		t.Fatalf("Open(/dev/null) = %v, want ErrNotTerminal", err)
	}
}
