package fb

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"math/rand"
	"testing"
	"time"

	"sumi/internal/glass/screen"
)

// TestGoldenPixels: one known colour in every format, byte for byte.
func TestGoldenPixels(t *testing.T) {
	c := []byte{0x12, 0xab, 0xf0, 0xff} // R, G, B, A
	for _, k := range []struct {
		name string
		fm   Format
		want []byte
	}{
		{"XRGB8888", XRGB8888, []byte{0xf0, 0xab, 0x12, 0}},
		{"XBGR8888", XBGR8888, []byte{0x12, 0xab, 0xf0, 0}},
		{"RGB888", RGB888, []byte{0xf0, 0xab, 0x12}},
		{"BGR888", BGR888, []byte{0x12, 0xab, 0xf0}},
		// 565: R 0x12>>3 = 2, G 0xab>>2 = 42, B 0xf0>>3 = 30: 0x155e.
		{"RGB565", RGB565, []byte{0x5e, 0x15}},
		// BGR565, through the general loop: B 30 << 11 | G 42 << 5 | R 2.
		{"BGR565", Format{16, Field{0, 5}, Field{5, 6}, Field{11, 5}}, []byte{0x42, 0xf5}},
		// ARGB1555-style 15-bit: R 2 << 10 | G 0xab>>3 = 21 << 5 | B 30.
		{"XRGB1555", Format{16, Field{10, 5}, Field{5, 5}, Field{0, 5}}, []byte{0xbe, 0x0a}},
	} {
		got := make([]byte, k.fm.Bits/8)
		convert(got, c, k.fm)
		if !bytes.Equal(got, k.want) {
			t.Errorf("%s: % x, want % x", k.name, got, k.want)
		}
	}
}

// TestFastPaths: the format-specific loops give the general loop's bytes.
func TestFastPaths(t *testing.T) {
	src := make([]byte, 4*997)
	rand.New(rand.NewSource(1)).Read(src)
	for _, fm := range []Format{XRGB8888, XBGR8888, RGB565} {
		a, b := make([]byte, 997*fm.Bits/8), make([]byte, 997*fm.Bits/8)
		convert(a, src, fm)
		convertAny(b, src, fm)
		if !bytes.Equal(a, b) {
			t.Errorf("%+v: the fast loop differs from the general one", fm)
		}
	}
}

func TestCheck(t *testing.T) {
	ok := Info{Width: 10, Height: 4, Stride: 40, Format: XRGB8888}
	for _, c := range []struct {
		name string
		in   Info
		size int
		fail bool
	}{
		{"fits", ok, 160, false},
		{"panned", Info{Width: 10, Height: 4, Stride: 40, Format: XRGB8888, Offset: 160}, 320, false},
		{"short", ok, 159, true},
		{"panned past the end", Info{Width: 10, Height: 4, Stride: 40, Format: XRGB8888, Offset: 1}, 160, true},
		{"stride too small", Info{Width: 10, Height: 4, Stride: 39, Format: XRGB8888}, 1000, true},
		{"zero width", Info{Height: 4, Stride: 40, Format: XRGB8888}, 1000, true},
		{"huge", Info{Width: MaxSide + 1, Height: 1, Stride: 4 * (MaxSide + 1), Format: XRGB8888}, 1 << 30, true},
		{"8 bits", Info{Width: 10, Height: 4, Stride: 10, Format: Format{8, Field{5, 3}, Field{2, 3}, Field{0, 2}}}, 1000, true},
		{"field outside", Info{Width: 10, Height: 4, Stride: 20, Format: Format{16, Field{12, 5}, Field{5, 6}, Field{0, 5}}}, 1000, true},
		{"empty field", Info{Width: 10, Height: 4, Stride: 20, Format: Format{16, Field{11, 0}, Field{5, 6}, Field{0, 5}}}, 1000, true},
	} {
		if err := c.in.check(c.size); (err != nil) != c.fail {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestDrawClips(t *testing.T) {
	in := Info{Width: 4, Height: 3, Stride: 20, Format: XRGB8888} // 4 bytes of padding a line
	f := &Framebuffer{info: in, mem: make([]byte, 60)}
	strip := image.NewRGBA(image.Rect(-2, 1, 9, 2))
	for x := -2; x < 9; x++ {
		strip.SetRGBA(x, 1, color.RGBA{uint8(x + 10), 0, 0, 255})
	}
	f.Draw(strip)
	for i, b := range f.mem {
		y, x := i/20, (i%20)/4
		want := byte(0)
		if y == 1 && x < 4 && i%4 == 2 {
			want = byte(x + 10)
		}
		if b != want {
			t.Fatalf("byte %d (x %d, y %d) = %d, want %d", i, x, y, b, want)
		}
	}
}

// TestReadKeys: bytes become key events; a lone ESC waits, then counts.
func TestReadKeys(t *testing.T) {
	r, w := io.Pipe()
	out := make(chan screen.Event, 16)
	go readKeys(r, out, 20*time.Millisecond)
	w.Write([]byte("q\x1b[A\x0c"))
	want := []screen.Event{
		{Kind: screen.KeyPress, Key: screen.Key{Code: screen.Rune, R: 'q'}},
		{Kind: screen.KeyPress, Key: screen.Key{Code: screen.Up}},
		{Kind: screen.Expose, W: MaxSide, H: MaxSide},
	}
	for _, e := range want {
		if got := <-out; got != e {
			t.Errorf("event %+v, want %+v", got, e)
		}
	}
	w.Write([]byte("\x1b"))
	select {
	case got := <-out:
		if got.Kind != screen.KeyPress || got.Key.Code != screen.Esc {
			t.Errorf("lone ESC gave %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lone ESC never arrived")
	}
	w.Close()
	if _, ok := <-out; ok {
		t.Error("events not closed when input ended")
	}
}
