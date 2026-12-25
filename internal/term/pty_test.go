//go:build linux

package term

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestPTY runs this test binary again inside a real pty (util-linux
// script(1)) and checks, with stty, what raw mode did to the terminal and
// that every way out restores it. The child empties PATH before it calls
// term, so term must work by system calls alone, with no stty(1) to run.
func TestPTY(t *testing.T) {
	if os.Getenv("SUMI_TERM_CHILD") == "1" {
		child()
		return
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("no script(1) to make a pty")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command("script", "-qec", self+" -test.run=^TestPTY$ -test.count=1", "/dev/null")
	c.Env = append(os.Environ(), "SUMI_TERM_CHILD=1")
	// script(1) stops at EOF on its stdin, so give it one that stays open.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	c.Stdin = r
	done := make(chan struct{})
	time.AfterFunc(30*time.Second, func() {
		select {
		case <-done:
		default:
			c.Process.Kill()
		}
	})
	out, err := c.CombinedOutput()
	close(done)
	r.Close()
	text := strings.ReplaceAll(string(out), "\r", "")
	t.Logf("child:\n%s", text)
	if err != nil {
		t.Fatalf("child: %v", err)
	}
	for _, want := range []string{
		"raw: -icanon -echo -isig -iexten -opost -icrnl -ixon -istrip -parenb cs8 min = 1; time = 0;",
		"no stty needed",
		"restored", "restore twice: ok",
		"size: 101x33", "resize: 120x40",
		"panic restored", "signal restored", "PTY OK",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("child output lacks %q", want)
		}
	}
}

func child() {
	fail := func(f string, a ...any) {
		fmt.Printf("FAIL "+f+"\n", a...)
		os.Exit(1)
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		fail("open /dev/tty: %v", err)
	}
	sttyPath, err := exec.LookPath("stty")
	if err != nil {
		fail("no stty for the checks: %v", err)
	}
	os.Setenv("PATH", "") // term itself may not run stty or anything else
	stty := func(args ...string) string {
		c := exec.Command(sttyPath, args...)
		c.Stdin = tty
		out, err := c.Output()
		if err != nil {
			fail("stty %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	before := stty("-g")
	t, err := Open(tty, tty)
	if err != nil {
		fail("Open: %v", err)
	}
	defer t.Close()

	if err := t.Raw(); err != nil {
		fail("Raw: %v", err)
	}
	a := " " + strings.Join(strings.Fields(stty("-a")), " ") + " "
	var got []string
	for _, m := range []string{"-icanon", "-echo", "-isig", "-iexten", "-opost",
		"-icrnl", "-ixon", "-istrip", "-parenb", "cs8", "min = 1;", "time = 0;"} {
		if strings.Contains(a, " "+m+" ") {
			got = append(got, m)
		}
	}
	fmt.Println("raw: " + strings.Join(got, " "))
	if _, err := exec.LookPath("stty"); err == nil {
		fail("PATH still finds stty")
	}
	fmt.Println("no stty needed")
	if err := t.Restore(); err != nil {
		fail("Restore: %v", err)
	}
	if stty("-g") != before {
		fail("Restore left %s, want %s", stty("-g"), before)
	}
	fmt.Println("restored")
	if err := t.Restore(); err != nil {
		fail("second Restore: %v", err)
	}
	fmt.Println("restore twice: ok")

	stty("cols", "101", "rows", "33")
	s, err := t.Size()
	if err != nil {
		fail("Size: %v", err)
	}
	fmt.Printf("size: %dx%d\n", s.Cols, s.Rows)

	ch := t.Resize()
	stty("cols", "120", "rows", "40") // the kernel sends SIGWINCH
	select {
	case s := <-ch:
		fmt.Printf("resize: %dx%d\n", s.Cols, s.Rows)
	case <-time.After(5 * time.Second):
		fail("no resize after SIGWINCH")
	}

	func() {
		defer func() {
			if r := recover(); r != "boom" {
				fail("recovered %v", r)
			}
		}()
		Run(t, func() error {
			if !strings.Contains(stty("-a"), "-icanon") {
				fail("not raw inside Run")
			}
			panic("boom")
		})
	}()
	if stty("-g") != before {
		fail("terminal not restored after panic")
	}
	fmt.Println("panic restored")

	codes := make(chan int, 1)
	exit = func(code int) { codes <- code; select {} }
	go Run(t, func() error {
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
		select {}
	})
	select {
	case <-codes:
	case <-time.After(5 * time.Second):
		fail("no exit after SIGTERM")
	}
	if stty("-g") != before {
		fail("terminal not restored after SIGTERM")
	}
	fmt.Println("signal restored")
	fmt.Println("PTY OK")
}
