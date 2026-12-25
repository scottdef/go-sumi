//go:build plan9

package term

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// state is the open /dev/consctl: the console stays raw while it is open
// with rawon written, and closing it turns raw off again.
type state struct{ ctl *os.File }

var stopSignals = []os.Signal{os.Interrupt, syscall.Note("hangup")}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && (fi.Name() == "cons" || fi.Mode()&os.ModeCharDevice != 0)
}

func makeRaw(t *Term) (state, error) {
	// A fixed device path, not a user path, so it needn't go through root.
	ctl, err := os.OpenFile("/dev/consctl", os.O_WRONLY, 0)
	if err != nil {
		return state{}, fmt.Errorf("term: %w", err)
	}
	if _, err := ctl.WriteString("rawon"); err != nil {
		ctl.Close()
		return state{}, fmt.Errorf("term: rawon: %w", err)
	}
	return state{ctl}, nil
}

func restore(t *Term, s state) error {
	_, err := s.ctl.WriteString("rawoff")
	if cerr := s.ctl.Close(); err == nil {
		err = cerr
	}
	return err
}

// size uses $COLUMNS and $LINES, as vt(1) sets them; rio's own window
// speaks no VT, so there is nothing to ask.
func size(t *Term) (Size, error) {
	s := Size{Cols: 80, Rows: 24}
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 && n <= maxDim {
		s.Cols = n
	}
	if n, err := strconv.Atoi(os.Getenv("LINES")); err == nil && n > 0 && n <= maxDim {
		s.Rows = n
	}
	return s, nil
}

func watchResize(t *Term) {}
