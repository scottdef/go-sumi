//go:build unix

package term

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
)

// state is stty -g's output, which stty accepts back as one argument on
// every Unix (GNU's colon list, BSD's gfmt1 form).
type state string

var stopSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// stty runs stty(1) on t's input and returns what it prints.
func stty(t *Term, args ...string) (string, error) {
	c := exec.Command("stty", args...)
	c.Stdin = t.in
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("term: stty %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

func makeRaw(t *Term) (state, error) {
	s, err := stty(t, "-g")
	if err != nil {
		return "", err
	}
	// raw is cfmakeraw's set but leaves IEXTEN (Ctrl-V, Ctrl-O) on GNU
	// stty, so clear that too; min 1 time 0 is a blocking read per byte.
	if _, err := stty(t, "raw", "-echo", "-iexten", "min", "1", "time", "0"); err != nil {
		stty(t, s)
		return "", err
	}
	return state(s), nil
}

func restore(t *Term, s state) error {
	_, err := stty(t, string(s))
	return err
}

func size(t *Term) (Size, error) {
	out, err := stty(t, "size") // "rows cols"
	if err != nil {
		return Size{}, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return Size{}, fmt.Errorf("term: stty size printed %q", out)
	}
	rows, err1 := strconv.Atoi(f[0])
	cols, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil || rows < 0 || cols < 0 || rows > maxDim || cols > maxDim {
		return Size{}, fmt.Errorf("term: stty size printed %q", out)
	}
	if rows == 0 || cols == 0 { // a pty nobody sized: assume the classic
		rows, cols = 24, 80
	}
	return Size{Cols: cols, Rows: rows}, nil
}

func watchResize(t *Term) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGWINCH)
	go func() {
		defer signal.Stop(sig)
		for {
			select {
			case <-sig:
				if s, err := size(t); err == nil {
					t.sendSize(s)
				}
			case <-t.quit:
				return
			}
		}
	}()
}
