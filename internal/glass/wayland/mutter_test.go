//go:build linux || freebsd || openbsd || netbsd || dragonfly

package wayland

import (
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestMutter is the live smoke: a real compositor (mutter, nested in an
// Xephyr that is nested in the desktop). It opens a window on the
// desktop, so it runs only when SUMI_WAYLAND=1 asks for it.
func TestMutter(t *testing.T) {
	if os.Getenv("SUMI_WAYLAND") != "1" {
		t.Skip("set SUMI_WAYLAND=1 to run the live smoke (it opens a window)")
	}
	xephyr, err1 := exec.LookPath("Xephyr")
	mutter, err2 := exec.LookPath("mutter")
	if err1 != nil || err2 != nil || os.Getenv("DISPLAY") == "" {
		t.Skip("needs Xephyr, mutter and a DISPLAY")
	}
	n := 90
	for ; n < 100; n++ {
		if _, err := os.Stat("/tmp/.X11-unix/X" + strconv.Itoa(n)); os.IsNotExist(err) {
			break
		}
	}
	// A short runtime directory: a socket's path must fit in 108 bytes.
	dir, err := os.MkdirTemp("/tmp", "sumi-wl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	start := func(name string, env []string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), env...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan struct{})
			go func() { cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				cmd.Process.Kill()
				<-done
			}
		})
	}
	waitFile := func(p string) {
		for i := 0; ; i++ {
			if _, err := os.Stat(p); err == nil {
				return
			}
			if i > 100 {
				t.Fatalf("%s never appeared", p)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	start(xephyr, nil, ":"+strconv.Itoa(n), "-screen", "640x480", "-ac", "-br", "-noreset")
	waitFile("/tmp/.X11-unix/X" + strconv.Itoa(n))
	start(mutter, []string{"DISPLAY=:" + strconv.Itoa(n), "XDG_RUNTIME_DIR=" + dir}, "--nested", "--wayland", "--no-x11")
	sock := filepath.Join(dir, "wayland-0")
	waitFile(sock)
	var win *Window
	for i := 0; ; i++ {
		if win, err = Open(sock, "sumi glass smoke", 300, 200); err == nil {
			break
		}
		if i > 50 {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer win.Close()
	win.mu.Lock()
	t.Logf("globals: %v", win.globals)
	win.mu.Unlock()
	w, h := win.Size()
	if err := win.Draw(pattern(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	// The compositor took the frame: it released the buffer, and the
	// connection still stands after a round trip.
	select {
	case <-win.released:
	case <-time.After(5 * time.Second):
		t.Error("mutter never released the buffer")
	}
	if err := win.roundTrip(); err != nil {
		t.Fatal(err)
	}
	// A second, partial frame.
	if err := win.Draw(pattern(image.Rect(10, 10, 60, 60))); err != nil {
		t.Fatal(err)
	}
	if err := win.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := win.roundTrip(); err != nil {
		t.Fatal(err)
	}
	win.mu.Lock()
	t.Logf("size %d×%d, keymap %d keys, repeat %d/s after %v, keyboard %v, pointer %v", win.w, win.h, len(win.keys), win.rate, win.delay, win.keyboard != 0, win.pointer != 0)
	us := len(win.keys) == len(usKeymap)
	win.mu.Unlock()
	if us {
		t.Log("(the keymap may be the US fallback: mutter sends it at keyboard focus)")
	}
}
