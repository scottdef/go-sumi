// dashboard draws the budget history (the budget-data branch's history.csv)
// as one self-contained HTML page, with go-echarts (PLAN §7, P6; T6.3).
//
// Usage: dashboard [-o index.html] history.csv
//
// history.csv rows are when,sha,name,value,limit,verdict: record-budget.sh
// prefixes when and sha to each row of sizes.csv, which holds sizegate's
// rows (binary,bytes,limit,verdict) and rssgate's (rss/… in bytes, cpu/…
// in ticks). The page carries echarts.min.js inline, under a CSP that
// admits only its own scripts by hash, so it works opened from disk, from
// the branch, or from any static host, and never reaches for a CDN.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-echarts/go-echarts/v2/charts"
	"github.com/go-echarts/go-echarts/v2/opts"

	sumicharts "sumi/internal/charts"
)

func main() {
	out := flag.String("o", "", "write the page here (default: stdout)")
	flag.Usage = func() { fmt.Fprintln(os.Stderr, "usage: dashboard [-o index.html] history.csv") }
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	f, err := os.Open(flag.Arg(0))
	if err != nil {
		die(err)
	}
	h, err := parse(f)
	f.Close()
	if err != nil {
		die(err)
	}
	if h.skipped > 0 {
		fmt.Fprintf(os.Stderr, "dashboard: skipped %d malformed rows\n", h.skipped)
	}
	var page bytes.Buffer
	if err := render(&page, h); err != nil {
		die(err)
	}
	if *out == "" {
		_, err = os.Stdout.Write(page.Bytes())
	} else {
		err = os.WriteFile(*out, page.Bytes(), 0o644)
	}
	if err != nil {
		die(err)
	}
}

func die(err error) { fmt.Fprintln(os.Stderr, "dashboard:", err); os.Exit(1) }

type row struct {
	value, limit int64
	verdict      string
}

type commit struct {
	sha  string
	when time.Time
	rows map[string]row
}

type history struct {
	commits []*commit // oldest first, in the order the file first names them
	names   []string  // every measure, sorted
	skipped int
}

const maxRows = 1 << 20 // years of CI at a few dozen rows a push

func parse(r io.Reader) (*history, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true
	h := &history{}
	bySHA := map[string]*commit{}
	names := map[string]bool{}
	for n := 0; ; n++ {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if n >= maxRows {
			return nil, fmt.Errorf("more than %d rows", maxRows)
		}
		var pe *csv.ParseError
		if errors.As(err, &pe) {
			h.skipped++
			continue
		}
		if err != nil {
			return nil, err
		}
		c, name, rw, ok := parseRow(rec)
		if !ok {
			h.skipped++
			continue
		}
		have := bySHA[c.sha]
		if have == nil {
			have = c
			bySHA[c.sha] = c
			h.commits = append(h.commits, c)
		}
		if c.when.After(have.when) {
			have.when = c.when // a re-run: the latest run's rows win
		}
		have.rows[name] = rw
		names[name] = true
	}
	for n := range names {
		h.names = append(h.names, n)
	}
	sort.Strings(h.names)
	return h, nil
}

var (
	shaRE  = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	nameRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)
)

func parseRow(f []string) (*commit, string, row, bool) {
	if len(f) != 6 || !shaRE.MatchString(f[1]) || !nameRE.MatchString(f[2]) {
		return nil, "", row{}, false
	}
	when, err := time.Parse(time.RFC3339, f[0])
	if err != nil {
		return nil, "", row{}, false
	}
	v, err1 := strconv.ParseInt(f[3], 10, 64)
	l, err2 := strconv.ParseInt(f[4], 10, 64)
	if err1 != nil || err2 != nil || v < 0 || l < 0 || f[5] != "ok" && f[5] != "OVER" {
		return nil, "", row{}, false
	}
	return &commit{sha: f[1], when: when.UTC(), rows: map[string]row{}}, f[2], row{v, l, f[5]}, true
}

// kind sorts a measure into its chart: binaries, memory, or CPU ticks.
func kind(name string) string {
	switch {
	case strings.HasPrefix(name, "rss/"):
		return "rss"
	case strings.HasPrefix(name, "cpu/"):
		return "cpu"
	}
	return "size"
}

const mib = 1 << 20

func render(w io.Writer, h *history) error {
	if len(h.commits) == 0 {
		return errors.New("no rows")
	}
	xs := make([]string, len(h.commits))
	for i, c := range h.commits {
		xs[i] = c.sha[:7]
	}
	first, last := h.commits[0], h.commits[len(h.commits)-1]
	sub := fmt.Sprintf("%d commits, %s to %s", len(h.commits), first.when.Format("2 Jan 2006"), last.when.Format("2 Jan 2006"))
	var body bytes.Buffer
	err := bodyTmpl.Execute(&body, map[string]any{
		"Script": template.JS(sumicharts.Source()),
		"Notice": sumicharts.Notice(),
		"Sub":    sub,
		"Last":   last.sha,
		"When":   last.when.Format("2 Jan 2006 15:04 UTC"),
		"Sizes":  sumicharts.Snippet(line(h, xs, "size", "sizes", "Binary size", "MiB")),
		"Memory": sumicharts.Snippet(line(h, xs, "rss", "memory", "Memory (RSS gates)", "MiB")),
		"Rows":   table(h),
	})
	if err != nil {
		return err
	}
	return pageTmpl.Execute(w, map[string]any{"CSP": csp(body.Bytes()), "Body": template.HTML(body.String())})
}

// line charts every measure of one kind, in MiB, with each gate drawn once.
func line(h *history, xs []string, k, id, title, unit string) *charts.Line {
	c := charts.NewLine()
	c.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			PageTitle: title, Width: "100%", Height: "420px", Renderer: "svg", ChartID: id,
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{Title: title}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "axis"}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Type: "scroll", Bottom: "0"}),
		charts.WithXAxisOpts(opts.XAxis{Type: "category", Name: "commit"}),
		charts.WithYAxisOpts(opts.YAxis{Type: "value", Name: unit}),
		charts.WithGridOpts(opts.Grid{Left: "56", Right: "96", Top: "56", Bottom: "72"}),
	)
	c.SetXAxis(xs)
	gated := map[int64]bool{}
	var top int64 // ECharts doesn't widen an axis for a mark line: fit the gates too
	for _, n := range h.names {
		if kind(n) != k {
			continue
		}
		pts := make([]opts.LineData, len(h.commits))
		var limit int64
		for i, cm := range h.commits {
			r, ok := cm.rows[n]
			if !ok {
				pts[i] = opts.LineData{Value: "-"} // ECharts' mark for no data: a gap
				continue
			}
			pts[i] = opts.LineData{Value: round(float64(r.value) / mib)}
			limit = r.limit
			top = max(top, r.value, r.limit)
		}
		so := []charts.SeriesOpts{charts.WithLineChartOpts(opts.LineChart{ShowSymbol: opts.Bool(len(xs) < 60)})}
		if limit > 0 && !gated[limit] {
			gated[limit] = true
			so = append(so,
				charts.WithMarkLineNameYAxisItemOpts(opts.MarkLineNameYAxisItem{
					Name: fmt.Sprintf("gate %g %s", round(float64(limit)/mib), unit), YAxis: round(float64(limit) / mib)}),
				charts.WithMarkLineStyleOpts(opts.MarkLineStyle{Symbol: []string{"none", "none"},
					Label: &opts.Label{Show: opts.Bool(true), Formatter: "{b}"}}))
		}
		c.AddSeries(strings.TrimPrefix(n, k+"/"), pts, so...)
	}
	if top > 0 {
		c.SetGlobalOptions(charts.WithYAxisOpts(opts.YAxis{Type: "value", Name: unit, Max: math.Ceil(float64(top) * 1.08 / mib)}))
	}
	return c
}

func round(x float64) float64 { return math.Round(x*1000) / 1000 }

type tableRow struct {
	Name, Value, Gate, Use, Change, Verdict string
	Over                                    bool
}

// table is the latest commit's measures, each against its gate and its
// first recorded value.
func table(h *history) []tableRow {
	last := h.commits[len(h.commits)-1]
	var out []tableRow
	for _, n := range h.names {
		r, ok := last.rows[n]
		if !ok {
			continue
		}
		t := tableRow{Name: n, Value: show(n, r.value), Gate: show(n, r.limit), Verdict: r.verdict, Over: r.verdict != "ok"}
		if r.limit > 0 {
			t.Use = fmt.Sprintf("%.0f%%", 100*float64(r.value)/float64(r.limit))
		}
		for _, c := range h.commits {
			if f, ok := c.rows[n]; ok {
				if c != last && f.value != 0 {
					t.Change = fmt.Sprintf("%+.1f%% since %s", 100*(float64(r.value)-float64(f.value))/float64(f.value), c.sha[:7])
				}
				break
			}
		}
		out = append(out, t)
	}
	return out
}

func show(name string, v int64) string {
	if kind(name) == "cpu" {
		return fmt.Sprintf("%d ticks", v)
	}
	return fmt.Sprintf("%.2f MiB", float64(v)/mib)
}

// go-echarts writes each chart's code as an inline script; the page's CSP
// names each inline script, echarts.min.js among them, by its hash.
var inline = regexp.MustCompile(`(?s)<script type="text/javascript">(.*?)</script>`)

func csp(body []byte) string {
	var src strings.Builder
	for _, m := range inline.FindAllSubmatch(body, -1) {
		sum := sha256.Sum256(m[1])
		src.WriteString(" 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'")
	}
	return "default-src 'none'; script-src" + src.String() + "; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'"
}

var pageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="{{.CSP}}">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>sumi budgets</title>
<style>
body { font: 15px/1.45 system-ui, sans-serif; margin: 2rem auto; max-width: 72rem; padding: 0 1rem; color: #222; }
h1 { font-size: 1.5rem; margin-bottom: .25rem; }
.sub { color: #666; margin-top: 0; }
table { border-collapse: collapse; width: 100%; margin: 1.5rem 0; font-variant-numeric: tabular-nums; }
th, td { text-align: left; padding: .3rem .6rem; border-bottom: 1px solid #ddd; }
td.n { text-align: right; }
tr.over td { color: #b60205; font-weight: 600; }
footer, details { color: #666; font-size: 13px; }
pre { white-space: pre-wrap; }
</style>
</head>
<body>
{{.Body}}
</body>
</html>
`))

var bodyTmpl = template.Must(template.New("body").Parse(`<script type="text/javascript">{{.Script}}</script>
<h1>sumi budgets</h1>
<p class="sub">{{.Sub}}. Latest: <code>{{.Last}}</code>, {{.When}}.</p>
{{.Sizes}}
{{.Memory}}
<table>
<thead><tr><th>measure</th><th>latest</th><th>gate</th><th>of gate</th><th>change</th><th></th></tr></thead>
<tbody>
{{range .Rows}}<tr{{if .Over}} class="over"{{end}}><td>{{.Name}}</td><td class="n">{{.Value}}</td><td class="n">{{.Gate}}</td><td class="n">{{.Use}}</td><td>{{.Change}}</td><td>{{.Verdict}}</td></tr>
{{end}}</tbody>
</table>
<footer>
<p>Drawn from the budget-data branch's history.csv by tools/dashboard (CLAUDE.md rule 6: binaries ≤ 16 MiB, sumi-glass ≤ 20 MiB; idle RSS ≤ 12 MiB, glass ≤ 18 MiB; peak ≤ 24 MiB).</p>
<details><summary>Charts by Apache ECharts 5.4.3, under the Apache License 2.0</summary><pre>{{.Notice}}</pre></details>
</footer>
`))
