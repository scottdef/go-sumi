//go:build !plan9 && !windows

package x11

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"sumi/internal/glass/screen"
)

// TestXephyr is the live smoke: a real X server, nested in the desktop's.
// It opens a window on the desktop, so it runs only when SUMI_XEPHYR=1
// asks for it, and Xephyr and a DISPLAY are there.
func TestXephyr(t *testing.T) {
	if os.Getenv("SUMI_XEPHYR") != "1" {
		t.Skip("set SUMI_XEPHYR=1 to run the live smoke (it opens a window)")
	}
	bin, err := exec.LookPath("Xephyr")
	if err != nil || os.Getenv("DISPLAY") == "" {
		t.Skip("no Xephyr or no DISPLAY")
	}
	n := 0
	for n = 90; n < 100; n++ {
		if _, err := os.Stat("/tmp/.X11-unix/X" + strconv.Itoa(n)); os.IsNotExist(err) {
			break
		}
	}
	cmd := exec.Command(bin, ":"+strconv.Itoa(n), "-screen", "320x240", "-ac", "-br", "-noreset")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// SIGTERM, not Kill: Xephyr removes its socket and lock file only
		// when it exits on its own.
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
	sock := fmt.Sprintf("/tmp/.X11-unix/X%d", n)
	for i := 0; ; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if i > 100 {
			t.Fatal("Xephyr's socket never appeared")
		}
		time.Sleep(100 * time.Millisecond)
	}
	var win *Window
	for i := 0; ; i++ { // the socket can exist a moment before it accepts
		if win, err = Open(fmt.Sprintf(":%d", n), "sumi glass smoke", 200, 100); err == nil {
			break
		}
		if i > 50 {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer win.Close()
	t.Logf("vendor %q, root %d×%d depth %d, visual masks %#x %#x %#x, %d bpp",
		win.x.setup.vendor, win.scr.width, win.scr.height, win.scr.visual.depth, win.scr.visual.red, win.scr.visual.green, win.scr.visual.blue, win.scr.visual.bitsPerPixel)
	// Draw once the window is exposed, then read it back.
	deadline := time.After(10 * time.Second)
	for exposed := false; !exposed; {
		select {
		case e := <-win.Events():
			exposed = e.Kind == screen.Expose
		case <-deadline:
			t.Fatal("no Expose")
		}
	}
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			src.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y * 2), uint8(255 - x), 255})
		}
	}
	for y := 0; y < 100; y += 32 {
		win.Draw(src.SubImage(image.Rect(0, y, 200, min(100, y+32))).(*image.RGBA))
	}
	win.Flush()
	r, err := win.x.roundTrip(getImage(win.wid, 0, 0, 200, 100))
	if err != nil {
		t.Fatal(err)
	}
	v := win.scr.visual
	bpp := int(v.bitsPerPixel) / 8
	row := 200 * bpp
	row += (int(v.unit)/8 - row%(int(v.unit)/8)) % (int(v.unit) / 8)
	bad := 0
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			var p uint32
			for k := 0; k < bpp; k++ {
				p |= uint32(r.data[y*row+x*bpp+k]) << (8 * k)
			}
			s := src.RGBAAt(x, y)
			if want := channel(s.R, v.red) | channel(s.G, v.green) | channel(s.B, v.blue); p&(v.red|v.green|v.blue) != want {
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of 20000 pixels read back differ", bad)
	}
}

// TestLiveHandshake authenticates to $DISPLAY with its real Xauthority
// cookie and sets up, without creating a window. It runs with the smoke.
func TestLiveHandshake(t *testing.T) {
	if os.Getenv("SUMI_XEPHYR") != "1" || os.Getenv("DISPLAY") == "" {
		t.Skip("set SUMI_XEPHYR=1, with a DISPLAY")
	}
	d, err := parseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	data, err := cookie(d, c.RemoteAddr())
	if err != nil || data == nil {
		t.Fatalf("no cookie for %+v: %v", d, err)
	}
	s, err := handshake(c, cookieName, data)
	if err != nil {
		t.Fatal(err)
	}
	sc := s.screens[0]
	t.Logf("%s: %q, %d screens, root %d×%d depth %d, max request %d units", os.Getenv("DISPLAY"), s.vendor, len(s.screens), sc.width, sc.height, sc.visual.depth, s.maxRequest)
}
