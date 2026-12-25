package fb

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// readSysfs reads geometry from a /sys/class/graphics/fbN directory:
// virtual_size ("W,H"), bits_per_pixel and stride. The format is the
// usual one for the depth; the device's ioctls refine it when they can.
func readSysfs(dir string) (Info, error) {
	read := func(name string) (string, error) {
		// sysfs attributes are one short line; never read more.
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("fb: %w", err)
		}
		defer f.Close()
		b := make([]byte, 64)
		n, _ := f.Read(b)
		return strings.TrimSpace(string(b[:n])), nil
	}
	num := func(name, s string) (int, error) {
		v, err := strconv.Atoi(s)
		if err != nil || v < 0 || v > MaxSide*4 {
			return 0, fmt.Errorf("fb: %s: bad value %q", name, s)
		}
		return v, nil
	}
	var in Info
	size, err := read("virtual_size")
	if err != nil {
		return in, err
	}
	w, h, ok := strings.Cut(size, ",")
	if !ok {
		return in, fmt.Errorf("fb: virtual_size: bad value %q", size)
	}
	if in.Width, err = num("virtual_size", w); err != nil {
		return in, err
	}
	if in.Height, err = num("virtual_size", h); err != nil {
		return in, err
	}
	bits, err := read("bits_per_pixel")
	if err != nil {
		return in, err
	}
	bpp, err := num("bits_per_pixel", bits)
	if err != nil {
		return in, err
	}
	switch bpp {
	case 32:
		in.Format = XRGB8888
	case 24:
		in.Format = RGB888
	case 16:
		in.Format = RGB565
	default:
		return in, fmt.Errorf("fb: %d bits per pixel is not supported (16, 24 or 32)", bpp)
	}
	stride, err := read("stride")
	if err != nil {
		return in, err
	}
	if in.Stride, err = num("stride", stride); err != nil {
		return in, err
	}
	return in, nil
}
