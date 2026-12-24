// Package md renders Markdown to HTML as it reads: CommonMark plus GFM
// tables, task lists and strikethrough. Raw HTML passes through unless Safe.
package md

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
)

type Options struct {
	Lines bool // data-line="N" on block elements, for scroll sync
	Safe  bool // omit raw HTML and javascript:-style link schemes
	// Highlight, if set, renders a fenced block's code for its language
	// (the info string's first word) as HTML, or reports false to fall
	// back to escaped text.
	Highlight func(lang, code string) (html string, ok bool)
}

// MaxLine bounds one source line; a longer one is an error, not a big allocation.
const MaxLine = 4 << 20

// Render reads src twice: once for link reference definitions (which may
// follow their use), then to render, emitting each top-level block as soon
// as it closes. Memory follows the largest block, not the document.
func Render(w io.Writer, src io.ReadSeeker, opt Options) error {
	refs := map[string]ref{}
	if err := parse(src, refs, func(*node) {}); err != nil {
		return err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("md: %w", err)
	}
	bw := bufio.NewWriterSize(w, 16<<10)
	r := &renderer{w: bw, opt: opt, last: '\n'}
	r.in.refs = refs
	if err := parse(src, refs, r.top); err != nil {
		return err
	}
	if r.err != nil {
		return fmt.Errorf("md: %w", r.err)
	}
	return bw.Flush()
}

// String renders a document held in memory.
func String(s string, opt Options) string {
	var b bytes.Buffer
	Render(&b, bytes.NewReader([]byte(s)), opt)
	return b.String()
}

func parse(src io.Reader, refs map[string]ref, emit func(*node)) error {
	p := newParser(refs, emit)
	sc := bufio.NewScanner(src)
	sc.Buffer(make([]byte, 0, 64<<10), MaxLine)
	sc.Split(splitLines)
	for sc.Scan() {
		p.incorporate(sc.Text())
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("md: a line is longer than %d MiB", MaxLine>>20)
		}
		return fmt.Errorf("md: %w", err)
	}
	p.finish()
	return nil
}

// splitLines splits on \n, \r\n and \r, as CommonMark's line endings.
func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	for i, c := range data {
		switch c {
		case '\n':
			return i + 1, data[:i], nil
		case '\r':
			if i+1 < len(data) {
				if data[i+1] == '\n' {
					return i + 2, data[:i], nil
				}
				return i + 1, data[:i], nil
			}
			if atEOF {
				return i + 1, data[:i], nil
			}
			return 0, nil, nil // is a \n next?
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
