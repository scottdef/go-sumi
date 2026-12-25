package term

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"
)

func TestParseCPR(t *testing.T) {
	for _, c := range []struct {
		in         string
		rows, cols int
		rest       string
		ok         bool
	}{
		{"\x1b[24;80R", 24, 80, "", true},
		{"ab\x1b[50;132Rcd", 50, 132, "abcd", true},
		{"\x1b[1;1R\x1b[9;9R", 1, 1, "\x1b[9;9R", true},
		{"x\x1b[24;80", 0, 0, "x\x1b[24;80", false}, // reply not complete yet
		{"\x1b[A\x1b[3;4R", 3, 4, "\x1b[A", true},   // an arrow key typed first is kept
		{"\x1b[;80R", 0, 0, "\x1b[;80R", false},
		{"\x1b[0;80R", 0, 0, "\x1b[0;80R", false},
		{"\x1b[99999999999999999999;1R", 0, 0, "\x1b[99999999999999999999;1R", false},
		{"", 0, 0, "", false},
	} {
		s, rest, ok := parseCPR([]byte(c.in))
		if ok != c.ok || s.Rows != c.rows || s.Cols != c.cols || string(rest) != c.rest {
			t.Errorf("parseCPR(%q) = %v, %q, %v; want %dx%d, %q, %v", c.in, s, rest, ok, c.cols, c.rows, c.rest, c.ok)
		}
	}
}

func FuzzCPR(f *testing.F) {
	f.Add([]byte("\x1b[24;80R"))
	f.Add([]byte("q\x1b[1;2R\x1b[O"))
	f.Fuzz(func(t *testing.T, b []byte) {
		in := bytes.Clone(b)
		s, rest, ok := parseCPR(b)
		if !bytes.Equal(b, in) {
			t.Fatal("parseCPR changed its input")
		}
		if !ok {
			if !bytes.Equal(rest, b) {
				t.Fatalf("no reply, but rest %q differs from input %q", rest, b)
			}
			return
		}
		if s.Rows < 1 || s.Cols < 1 || s.Rows > maxDim || s.Cols > maxDim {
			t.Fatalf("size %v out of range", s)
		}
		if len(rest) >= len(b) {
			t.Fatalf("a reply was found but nothing was removed: %q", b)
		}
	})
}

type fake struct {
	raw, restores int
	rawErr        error
}

func (f *fake) Raw() error     { f.raw++; return f.rawErr }
func (f *fake) Restore() error { f.restores++; return nil }

func TestRunRestores(t *testing.T) {
	f := &fake{}
	want := errors.New("done")
	if err := Run(f, func() error { return want }); err != want {
		t.Fatalf("Run = %v, want %v", err, want)
	}
	if f.raw != 1 || f.restores != 1 {
		t.Fatalf("raw %d, restores %d; want 1, 1", f.raw, f.restores)
	}
}

func TestRunRestoresOnPanic(t *testing.T) {
	f := &fake{}
	defer func() {
		if r := recover(); r != "boom" {
			t.Fatalf("recovered %v, want the panic to pass through", r)
		}
		if f.restores != 1 {
			t.Fatalf("restores %d, want 1 before the panic propagates", f.restores)
		}
	}()
	Run(f, func() error { panic("boom") })
}

func TestRunRawFails(t *testing.T) {
	f := &fake{rawErr: errors.New("no tty")}
	ran := false
	if err := Run(f, func() error { ran = true; return nil }); err == nil || ran {
		t.Fatalf("Run = %v, ran %v; want the error and f not run", err, ran)
	}
}

func TestRunRestoresOnSignal(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
		t.Skip("a process can't signal itself here")
	}
	f := &fake{}
	codes := make(chan int, 1)
	exit = func(code int) { codes <- code; select {} }
	defer func() { exit = os.Exit }()
	go Run(f, func() error {
		p, _ := os.FindProcess(os.Getpid())
		if err := p.Signal(stopSignals[0]); err != nil {
			t.Error(err)
		}
		select {}
	})
	if code := <-codes; code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if f.restores != 1 {
		t.Fatalf("restores %d, want 1", f.restores)
	}
}

func TestOpenNotATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if _, err := Open(r, w); !errors.Is(err, ErrNotTerminal) {
		t.Fatalf("Open(pipe) = %v, want ErrNotTerminal", err)
	}
}
