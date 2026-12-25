//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTUIEndToEnd runs the real binary in a pty (util-linux script(1)),
// types into it, and checks the file it saved and that the terminal's
// mode is exactly what it was before.
func TestTUIEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("no script(1) to make a pty")
	}
	bin := filepath.Join(t.TempDir(), "sumi")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# Hi\n"), 0o644)

	shell := "stty cols 100 rows 30; stty -g; " + bin + " tui " + dir + "; echo exit=$?; stty -g"
	c := exec.Command("script", "-qec", shell, "/dev/null")
	keys, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c.Stdin = keys
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	keys.Close()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	for _, k := range []string{"\r", "hello ", "\x13", "\x11"} { // open, type, ^S, ^Q
		time.Sleep(400 * time.Millisecond)
		w.Write([]byte(k))
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("script: %v\n%q", err, out.String())
		}
	case <-time.After(15 * time.Second):
		c.Process.Kill()
		t.Fatalf("sumi tui didn't quit\n%q", out.String())
	}
	w.Close()

	got, _ := os.ReadFile(filepath.Join(dir, "a.md"))
	if string(got) != "hello # Hi\n" {
		t.Errorf("saved %q", got)
	}
	text := strings.ReplaceAll(out.String(), "\r", "")
	for _, want := range []string{"\x1b[?1049h", "\x1b[?1049l", "exit=0"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	var modes []string
	for _, l := range strings.Split(text, "\n") {
		if strings.Count(l, ":") > 10 && !strings.Contains(l, "\x1b") { // stty -g's colon list
			modes = append(modes, l)
		}
	}
	if len(modes) != 2 || modes[0] != modes[1] {
		t.Errorf("terminal mode before and after: %q", modes)
	}
}

// TestTUIAutosave: with -autosave, typing is saved without ^S, a save
// that fails (the directory turned read-only) is retried, and ^Q then
// quits at once because nothing is unsaved.
func TestTUIAutosave(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("no script(1) to make a pty")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the read-only directory")
	}
	bin := filepath.Join(t.TempDir(), "sumi")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# Hi\n"), 0o644)
	defer os.Chmod(dir, 0o755)

	c := exec.Command("script", "-qec", "stty cols 100 rows 30; "+bin+" tui -autosave "+dir+"; echo exit=$?", "/dev/null")
	keys, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c.Stdin = keys
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	keys.Close()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	read := func() string { b, _ := os.ReadFile(filepath.Join(dir, "a.md")); return string(b) }

	time.Sleep(400 * time.Millisecond)
	w.Write([]byte("\r")) // open a.md
	time.Sleep(400 * time.Millisecond)
	os.Chmod(dir, 0o555) // the first saves fail: at 2 s, then the retry 1 s later
	w.Write([]byte("hi "))
	time.Sleep(3500 * time.Millisecond)
	if got := read(); got != "# Hi\n" {
		t.Fatalf("saved %q into a read-only directory", got)
	}
	os.Chmod(dir, 0o755) // the retry 2 s after that works
	time.Sleep(2500 * time.Millisecond)
	if got := read(); got != "hi # Hi\n" {
		t.Errorf("after the retry the file is %q", got)
	}
	w.Write([]byte("\x11")) // one ^Q: nothing unsaved
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("script: %v\n%q", err, out.String())
		}
	case <-time.After(10 * time.Second):
		c.Process.Kill()
		t.Fatalf("one ^Q didn't quit, so the text was still unsaved\n%q", out.String())
	}
	w.Close()
	if !strings.Contains(out.String(), "exit=0") {
		t.Errorf("exit status: %q", out.String())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}
