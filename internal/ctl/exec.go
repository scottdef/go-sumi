package ctl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"sumi/internal/root"
)

// Shell commands (-exec only) are bounded in time and in output.
const (
	ExecTimeout = 10 * time.Minute
	MaxOutput   = 1 << 20
)

var errOutput = errors.New("output over 1 MiB: stopped")

// shell is the system's command interpreter.
func shell(line string) []string {
	switch runtime.GOOS {
	case "windows":
		return []string{"cmd", "/c", line}
	case "plan9":
		return []string{"rc", "-c", line}
	}
	return []string{"sh", "-c", line}
}

// start runs line in the issuing file's directory with stdout and stderr
// joined into w, and returns the wait.
func (s *Server) start(ctx context.Context, c Context, line string, w io.Writer) (func() error, error) {
	dir := "."
	if c.File != "" {
		dir = path.Dir(c.File)
	}
	dir, err := root.Clean(dir)
	if err != nil {
		return nil, err
	}
	if fi, err := s.env.API.Root.Stat(dir); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, &fs.PathError{Op: "exec", Path: dir, Err: errors.New("not a directory")}
	}
	ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
	argv := shell(line)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = filepath.Join(s.env.API.Root.Dir(), filepath.FromSlash(dir))
	out := &limited{w: w, n: MaxOutput, full: cancel}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return func() error {
		defer cancel()
		err := cmd.Wait()
		switch {
		case out.over:
			return errOutput
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return fmt.Errorf("stopped after %v", ExecTimeout)
		case err != nil:
			return err // "exit status 1": the output says why
		}
		return nil
	}, nil
}

// limited passes on at most n bytes, then calls full once. It is shared by
// a process's stdout and stderr, hence the lock.
type limited struct {
	mu   sync.Mutex
	w    io.Writer
	n    int
	over bool
	full func()
}

func (l *limited) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.over {
		return 0, errOutput
	}
	if len(b) > l.n {
		l.w.Write(b[:l.n])
		l.n, l.over = 0, true
		if l.full != nil {
			l.full()
		}
		return 0, errOutput
	}
	l.n -= len(b)
	return l.w.Write(b)
}
