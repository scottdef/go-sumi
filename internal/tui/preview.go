package tui

import (
	"bytes"
	"io"
	"path"
	"strings"

	"sumi/internal/hl"
	"sumi/internal/md"
)

// MaxPreview bounds how much of a file the preview pane renders, so
// typing in a big document stays quick and memory stays flat.
const MaxPreview = 512 << 10

// previewKind says how a file previews: "md", "html", or "" for not at all.
func previewKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown":
		return "md"
	case ".html", ".htm":
		return "html"
	}
	return ""
}

func highlight(lang, code string) (string, bool) {
	if !hl.Known(lang) {
		return "", false
	}
	return hl.String(lang, code), true
}

// renderPreview lays out the first MaxPreview bytes of src, of kind, at
// width. Markdown goes through md, the same renderer as the browser
// preview, with raw HTML and script links left out.
func renderPreview(src io.ReaderAt, size int64, kind string, width int) ([]Line, error) {
	n := min(size, MaxPreview)
	sr := io.NewSectionReader(src, 0, n)
	var page []byte
	switch kind {
	case "md":
		var b bytes.Buffer
		if err := md.Render(&b, sr, md.Options{Safe: true, Highlight: highlight}); err != nil {
			return nil, err
		}
		page = b.Bytes()
	case "html":
		page = make([]byte, n)
		if _, err := sr.ReadAt(page, 0); err != nil && err != io.EOF {
			return nil, err
		}
	default:
		return nil, nil
	}
	lines := htmlText(page, width)
	if size > MaxPreview {
		lines = append(lines, nil, Line{{clip("… preview shows the first 512 KiB", width), gray}})
	}
	return lines, nil
}
