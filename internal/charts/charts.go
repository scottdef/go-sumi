// Package charts draws sumi's charts with go-echarts, from the embedded
// echarts.min.js, under a CSP that admits only the chart's own script.
package charts

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-echarts/go-echarts/v2/charts"
	"github.com/go-echarts/go-echarts/v2/opts"
	"github.com/go-echarts/go-echarts/v2/render"
)

// The script is a string so it stays in the binary's read-only data:
// ReadFile on an embed.FS would copy its 1 MB onto the heap at startup.
//
//go:embed assets/echarts.min.js
var script string

//go:embed assets/NOTICE assets/LICENSE
var notices embed.FS

// SHA256 is the vendored script's hash (assets/README.md; the test checks
// it). Its prefix is the ETag, so nothing hashes 1 MB at startup.
const SHA256 = "987554a0014ad7be585eccc91c4329d050b40c2c0ebd2e8ec84adca82c0eb843"

var etag = `"` + SHA256[:16] + `"`

// Script is the path echarts.min.js is served at; AssetsHost "/" points
// every chart at it.
const Script = "/echarts.min.js"

// Asset serves GET and HEAD of echarts.min.js. Mount it behind guard.
func Asset() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		h.Set("ETag", etag)
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "echarts.min.js", time.Time{}, strings.NewReader(script))
	})
}

// Source is echarts.min.js itself, for a page that must stand alone (the
// budget dashboard, T6.3) and so carries the script inline.
func Source() string { return script }

// Notice is ECharts' NOTICE file, which any page carrying Source must
// reproduce (Apache-2.0 §4).
func Notice() string {
	b, _ := notices.ReadFile("assets/NOTICE")
	return string(b)
}

// Series is one line: Y over X.
type Series struct {
	Name string
	X, Y []float64
}

// Line is a line chart of series on value axes, drawing from Script. id
// is its element's id (and echarts.getInstanceByDom finds it there); ""
// picks one.
func Line(id, title, subtitle, xName, yName string, ss ...Series) *charts.Line {
	c := charts.NewLine()
	c.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			PageTitle: title, AssetsHost: "/", Width: "100%", Height: "360px", Renderer: "svg", ChartID: id,
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{Title: title, Subtitle: subtitle}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "axis"}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(len(ss) > 1), Top: "bottom"}),
		charts.WithXAxisOpts(opts.XAxis{Type: "value", Name: xName}),
		charts.WithYAxisOpts(opts.YAxis{Type: "value", Name: yName}),
		charts.WithGridOpts(opts.Grid{Left: "56", Right: "56", Top: "72"}),
	)
	for _, s := range ss {
		pts := make([]opts.LineData, len(s.X))
		for i := range s.X {
			pts[i] = opts.LineData{Value: []float64{s.X[i], s.Y[i]}}
		}
		c.AddSeries(s.Name, pts, charts.WithLineChartOpts(opts.LineChart{Step: "end", ShowSymbol: opts.Bool(false)}))
	}
	return c
}

// go-echarts writes the chart's code as inline scripts. Rather than admit
// 'unsafe-inline', the page's CSP names each one by its hash.
var inline = regexp.MustCompile(`(?s)<script type="text/javascript">(.*?)</script>`)

// CSP is the policy for a rendered chart page: scripts from this origin
// (echarts.min.js) and the page's own inline scripts by hash; inline style
// (go-echarts sizes the chart with it); framable by the UI only.
func CSP(page []byte) string {
	var src strings.Builder
	for _, m := range inline.FindAllSubmatch(page, -1) {
		sum := sha256.Sum256(m[1])
		src.WriteString(" 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'")
	}
	return "default-src 'none'; script-src 'self'" + src.String() + "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'self'"
}

// Write renders c as a whole page with its CSP.
func Write(w http.ResponseWriter, c render.Renderer) error {
	var b bytes.Buffer
	if err := c.Render(&b); err != nil {
		return err
	}
	return Send(w, b.Bytes(), "")
}

// Snippet is c's element and inline script, to place in a page of one's
// own; send that page with Send so its CSP admits the script.
func Snippet(c render.Renderer) template.HTML {
	s := c.RenderSnippet()
	return template.HTML(s.Element + s.Script)
}

// Send writes an HTML page holding charts, under CSP(page) plus extra
// directives (such as "; frame-src 'self'").
func Send(w http.ResponseWriter, page []byte, extra string) error {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", CSP(page)+extra)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	_, err := w.Write(page)
	return err
}
