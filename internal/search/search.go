// Package search greps the tree as it walks it: regexp per line, streamed
// to the client, with memory bounded by one read buffer.
package search

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sumi/internal/root"
)

// Bounds: a search answers at most MaxMatches lines of at most MaxText
// bytes, and holds one Chunk of a file at a time. A line longer than a
// chunk is searched chunk by chunk, so a match across that seam is missed.
const (
	MaxMatches = 1000
	MaxText    = 200
	Chunk      = 64 << 10
	Sniff      = 8 << 10 // a NUL in the first 8 KiB marks a binary file, skipped
)

// Match is one hit; Line counts from 1.
type Match struct {
	Path string
	Line int
	Text string
}

// Stats sums up a search.
type Stats struct {
	Matches, Files, Searched int
	Bytes                    int64
	Truncated                bool
}

func skipDir(name string) bool {
	switch name {
	case ".git", ".hg", ".svn", ".sumi-trash":
		return true
	}
	return false
}

// Tree searches every regular file under r for re, calling emit for each
// hit until it returns false, MaxMatches is reached or ctx ends.
func Tree(ctx context.Context, r *root.Root, re *regexp.Regexp, emit func(Match) bool) (Stats, error) {
	var st Stats
	buf := bufio.NewReaderSize(nil, Chunk)
	var walk func(dir string) bool
	walk = func(dir string) bool {
		ents, err := r.ReadDir(dir)
		if err != nil {
			return true
		}
		for _, e := range ents {
			if ctx.Err() != nil {
				return false
			}
			p := e.Name()
			if dir != "." {
				p = dir + "/" + p
			}
			switch {
			case e.IsDir():
				if !skipDir(e.Name()) && !walk(p) {
					return false
				}
			case e.Type().IsRegular():
				if !file(ctx.Done(), r, p, re, buf, &st, emit) {
					return false
				}
			}
		}
		return true
	}
	walk(".")
	return st, ctx.Err()
}

// file searches one file; false means stop everything. done is checked
// per line (a lock-free receive), so a client that leaves mid-file stops it.
func file(done <-chan struct{}, r *root.Root, p string, re *regexp.Regexp, buf *bufio.Reader, st *Stats, emit func(Match) bool) bool {
	f, err := r.Open(p)
	if err != nil {
		return true
	}
	defer f.Close()
	buf.Reset(f)
	if head, _ := buf.Peek(Sniff); bytes.IndexByte(head, 0) >= 0 {
		return true
	}
	st.Searched++
	hit := false
	line := 1
	for {
		select {
		case <-done:
			return false
		default:
		}
		b, err := buf.ReadSlice('\n')
		st.Bytes += int64(len(b))
		if len(b) > 0 && re.Match(b) {
			if !hit {
				hit = true
				st.Files++
			}
			if st.Matches == MaxMatches {
				st.Truncated = true
				return false
			}
			st.Matches++
			if !emit(Match{p, line, text(b)}) {
				return false
			}
		}
		if err == nil {
			line++
		} else if err != bufio.ErrBufferFull {
			return true // EOF or a read error: on to the next file
		}
	}
}

// text trims the line ending and cuts at MaxText on a rune boundary.
func text(b []byte) string {
	b = bytes.TrimRight(b, "\r\n")
	if len(b) > MaxText {
		n := MaxText
		for n > 0 && !utf8.RuneStart(b[n]) {
			n--
		}
		return strings.ToValidUTF8(string(b[:n]), "�") + "…"
	}
	return strings.ToValidUTF8(string(b), "�")
}

// Quote writes a path so "path:line: text" splits unambiguously: Go-quoted
// when it holds a colon, a space, a leading quote or anything unprintable.
func Quote(p string) string {
	if strings.HasPrefix(p, `"`) || strings.ContainsFunc(p, func(r rune) bool { return r == ':' || r == ' ' || !unicode.IsPrint(r) }) {
		return strconv.Quote(p)
	}
	return p
}

// Handler is GET /api/search?q=<regexp>[&i=1][&lit=1]: one "path:line: text"
// line per hit as it is found, then "-- <summary>". Mount it behind guard.
func Handler(r *root.Root) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		pat := q.Get("q")
		if pat == "" {
			http.Error(w, "q required", http.StatusBadRequest)
			return
		}
		if q.Get("lit") == "1" {
			pat = regexp.QuoteMeta(pat)
		}
		if q.Get("i") == "1" {
			pat = "(?i)" + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		rc := http.NewResponseController(w)
		bw := bufio.NewWriter(w)
		t0, last := time.Now(), time.Now()
		st, err := Tree(req.Context(), r, re, func(m Match) bool {
			fmt.Fprintf(bw, "%s:%d: %s\n", Quote(m.Path), m.Line, m.Text)
			if time.Since(last) > 100*time.Millisecond { // stream: the first hits show while the walk goes on
				last = time.Now()
				bw.Flush()
				rc.Flush()
			}
			return true
		})
		if err != nil {
			return // the client went away
		}
		more := ""
		if st.Truncated {
			more = fmt.Sprintf(" (stopped at %d)", MaxMatches)
		}
		fmt.Fprintf(bw, "-- %d matches%s in %d files · %d files searched · %.1f MiB · %v\n",
			st.Matches, more, st.Files, st.Searched, float64(st.Bytes)/(1<<20), time.Since(t0).Round(time.Millisecond))
		bw.Flush()
	})
}
