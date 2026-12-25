package netpane

import (
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"sumi/internal/sim"
)

// Source is what the page-load estimate needs of the preview origin: its
// handler, which it replays against, and the sets of paths pages loaded.
type Source interface {
	http.Handler
	Loaded(sid string) []string // page first
	Sessions() []string         // least recently loaded first
}

// URLPath is how a browser asks for a loaded-set name: an index.html as its
// directory (asking for /x/index.html itself gets a redirect there, a round
// trip the browser never made), Markdown with ?render as the frame shows it.
func URLPath(name string) string {
	dir := strings.HasSuffix(name, "index.html") && (name == "index.html" || strings.HasSuffix(name, "/index.html"))
	if dir {
		name = strings.TrimSuffix(name, "index.html")
	}
	p := (&url.URL{Path: "/" + name}).EscapedPath()
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown":
		p += "?render"
	}
	return p
}

// LoadRow is one profile's page-load estimate.
type LoadRow struct {
	Profile   string
	Doc, Page time.Duration
	Failed    int // requests that did not get a 2xx
	Err       string
}

// Load is the latest preview page and its estimate over every profile, or
// its estimate beside a measurement.
type Load struct {
	Page    string // the document's loaded-set name
	Assets  int
	Rows    []LoadRow
	Compare []CompareRow
}

// MeasureRuns is how many times the pane measures each profile; the fastest counts.
const MeasureRuns = 3

// estimateLoad replays the latest preview page over each profile: on the
// fake clock (run), and also through a real tunnel (measure); with neither
// it only describes the page.
func estimateLoad(src Source, host string, run, measure bool) *Load {
	if src == nil {
		return nil
	}
	ss := src.Sessions()
	if len(ss) == 0 {
		return nil
	}
	names := src.Loaded(ss[len(ss)-1])
	if len(names) == 0 {
		return nil
	}
	l := &Load{Page: names[0], Assets: len(names) - 1}
	assets := make([]string, len(names)-1)
	for i, n := range names[1:] {
		assets[i] = URLPath(n)
	}
	if measure {
		for _, p := range Profiles {
			l.Compare = append(l.Compare, Compare(src, host, p, URLPath(names[0]), assets, MeasureRuns))
		}
		return l
	}
	if !run {
		return l
	}
	for _, p := range Profiles {
		s, err := Spec([]string{"-mbit=" + p.Mbit, "-latency=" + p.Latency})
		row := LoadRow{Profile: p.Name}
		if err == nil {
			var r sim.PageResult
			r, err = sim.PageLoad(sim.Page{Latency: s.Latency, BitsPerSec: s.BitsPerSec, Window: s.Window,
				Handler: src, Host: host, Doc: URLPath(names[0]), Assets: assets})
			row.Doc, row.Page = r.Doc.Round(time.Millisecond), r.Virtual.Round(time.Millisecond)
			for _, c := range r.Status {
				if c < 200 || c > 299 {
					row.Failed++
				}
			}
		}
		if err != nil {
			row.Err = err.Error()
		}
		l.Rows = append(l.Rows, row)
	}
	return l
}

func (r LoadRow) String() string {
	return fmt.Sprintf("%-6s document %v · page %v", r.Profile, r.Doc, r.Page)
}
