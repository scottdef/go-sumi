package layout

import (
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the formats <img> may name
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"strings"

	"sumi/internal/root"
)

// MaxImageFile caps the bytes read for one image.
const MaxImageFile = 8 << 20

// ErrImageTooLarge reports an image over the pixel or byte caps.
var ErrImageTooLarge = errors.New("layout: image too large")

// RootImages loads <img src> through r, relative to the document at doc
// (a slash path inside r). Only relative and root-absolute paths are
// loaded: a src with a scheme, or one that leaves r, is not.
func RootImages(r *root.Root, doc string) func(src string, maxPixels int) (image.Image, error) {
	return func(src string, maxPixels int) (image.Image, error) {
		if i := strings.IndexAny(src, "?#"); i >= 0 {
			src = src[:i]
		}
		if src == "" || strings.Contains(src, ":") || strings.HasPrefix(src, "//") || strings.Contains(src, "\\") {
			return nil, fmt.Errorf("layout: image %q is not a local path", src)
		}
		p := src
		if !strings.HasPrefix(p, "/") {
			p = path.Join(path.Dir("/"+doc), p)
		}
		p = strings.TrimPrefix(path.Clean(p), "/")
		f, err := r.Open(p)
		if err != nil {
			return nil, fmt.Errorf("layout: %w", err)
		}
		defer f.Close()
		return DecodeImage(f, maxPixels)
	}
}

// DecodeImage reads the header first and refuses an image over
// maxPixels (or MaxImagePixels) before decoding any pixels.
func DecodeImage(rs io.ReadSeeker, maxPixels int) (image.Image, error) {
	lim := func() io.Reader { return io.LimitReader(rs, MaxImageFile) }
	cfg, _, err := image.DecodeConfig(lim())
	if err != nil {
		return nil, fmt.Errorf("layout: %w", err)
	}
	px := cfg.Width * cfg.Height
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 1<<15 || cfg.Height > 1<<15 || px > min(maxPixels, MaxImagePixels) {
		return nil, ErrImageTooLarge
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("layout: %w", err)
	}
	img, _, err := image.Decode(lim())
	if err != nil {
		return nil, fmt.Errorf("layout: %w", err)
	}
	return img, nil
}
