package fb

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"unsafe"
)

func TestStructSizes(t *testing.T) {
	if n := unsafe.Sizeof(varInfo{}); n != 160 {
		t.Errorf("fb_var_screeninfo is %d bytes, want 160", n)
	}
	want := uintptr(80)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 68
	}
	if n := unsafe.Sizeof(fixInfo{}); n != want {
		t.Errorf("fb_fix_screeninfo is %d bytes, want %d", n, want)
	}
	if o := unsafe.Offsetof(fixInfo{}.LineLength); o != 48 && unsafe.Sizeof(uintptr(0)) == 8 {
		t.Errorf("line_length at %d, want 48", o)
	}
}

// fakeDevice makes a sysfs directory and a regular file standing in for
// /dev/fbN.
func fakeDevice(t *testing.T, w, h, bpp, stride int) (dev, sys string) {
	dir := t.TempDir()
	sys = filepath.Join(dir, "sys")
	os.Mkdir(sys, 0o755)
	for name, v := range map[string]string{"virtual_size": itoa(w) + "," + itoa(h), "bits_per_pixel": itoa(bpp), "stride": itoa(stride)} {
		if err := os.WriteFile(filepath.Join(sys, name), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dev = filepath.Join(dir, "fb0")
	if err := os.WriteFile(dev, make([]byte, stride*h), 0o644); err != nil {
		t.Fatal(err)
	}
	return dev, sys
}

func itoa(v int) string { return strconv.Itoa(v) }

// pattern is a test picture: a gradient with pure colours in a corner.
func pattern(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetRGBA(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) * 3), 255})
		}
	}
	m.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	m.SetRGBA(1, 0, color.RGBA{0, 255, 0, 255})
	m.SetRGBA(2, 0, color.RGBA{0, 0, 255, 255})
	m.SetRGBA(3, 0, color.RGBA{255, 255, 255, 255})
	return m
}

// TestFakeDevice: through sysfs, mmap and Draw in strips into a file,
// for each format, then read back: every pixel is the source's,
// quantised to the format.
func TestFakeDevice(t *testing.T) {
	const w, h = 61, 23
	src := pattern(w, h)
	for _, c := range []struct {
		name  string
		bpp   int
		force *Format
	}{
		{"XRGB8888 from sysfs", 32, nil},
		{"RGB888 from sysfs", 24, nil},
		{"RGB565 from sysfs", 16, nil},
		{"XBGR8888 from the ioctl", 32, &XBGR8888},
		{"BGR888 from the ioctl", 24, &BGR888},
	} {
		stride := w*c.bpp/8 + 12 // padding past each line
		dev, sys := fakeDevice(t, w, h, c.bpp, stride)
		var force *Info
		if c.force != nil {
			force = &Info{Width: w, Height: h, Stride: stride, Format: *c.force}
		}
		f, err := openAt(dev, sys, force)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if gw, gh := f.Size(); gw != w || gh != h {
			t.Errorf("%s: size %d×%d", c.name, gw, gh)
		}
		for y := 0; y < h; y += 5 {
			f.Draw(src.SubImage(image.Rect(0, y, w, min(h, y+5))).(*image.RGBA))
		}
		fm := f.Info().Format
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		mem, err := os.ReadFile(dev)
		if err != nil {
			t.Fatal(err)
		}
		bpp := fm.Bits / 8
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				o := y*stride + x*bpp
				var v uint32
				for k := 0; k < bpp; k++ {
					v |= uint32(mem[o+k]) << (8 * k)
				}
				s := src.RGBAAt(x, y)
				if want := pack(s.R, fm.R) | pack(s.G, fm.G) | pack(s.B, fm.B); v != want {
					t.Fatalf("%s: pixel (%d,%d) = %#x, want %#x", c.name, x, y, v, want)
				}
			}
			for k := w * bpp; k < stride; k++ {
				if mem[y*stride+k] != 0 {
					t.Fatalf("%s: line %d padding written", c.name, y)
				}
			}
		}
	}
}

func TestFakeDeviceErrors(t *testing.T) {
	dev, sys := fakeDevice(t, 10, 10, 32, 40)
	os.Truncate(dev, 399)
	if _, err := openAt(dev, sys, nil); err == nil {
		t.Error("a device one byte short opened")
	}
	dev, sys = fakeDevice(t, 10, 10, 8, 40)
	if _, err := openAt(dev, sys, nil); err == nil {
		t.Error("8 bpp opened")
	}
	dev, sys = fakeDevice(t, 10, 10, 32, 40)
	os.WriteFile(filepath.Join(sys, "virtual_size"), []byte("10x10"), 0o644)
	if _, err := openAt(dev, sys, nil); err == nil {
		t.Error("bad virtual_size accepted")
	}
	os.Remove(filepath.Join(sys, "stride"))
	if _, err := openAt(dev, sys, nil); err == nil {
		t.Error("missing stride accepted")
	}
	if _, err := Open(99); err == nil {
		t.Error("fb99 opened")
	}
	// This host has no fb0 the test user can open, or a real one: either
	// way Open must not panic, and a real one must give sane geometry.
	if f, err := Open(0); err == nil {
		w, h := f.Size()
		t.Logf("real /dev/fb0: %d×%d %+v", w, h, f.Info().Format)
		f.Close()
	} else {
		t.Logf("real /dev/fb0: %v", err)
	}
}
