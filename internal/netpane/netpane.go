// Package netpane is the Network pane's server side: sim and tunnel
// results as pages on the UI origin, charted with go-echarts.
package netpane

import (
	"flag"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"sumi/internal/charts"
	"sumi/internal/sim"
)

// Every is the sample interval of a charted estimate, before sim halves it
// to stay under sim.MaxSamples.
const Every = 100 * time.Millisecond

// Args turns a query into sim flags: ?mbit=4&clients=2 is -mbit=4 -clients=2.
// Keys are sorted so a repeated flag resolves the same way every time.
func Args(q url.Values) []string {
	var args []string
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range q {
			if !yield(k) {
				return
			}
		}
	}) {
		for _, v := range q[k] {
			args = append(args, "-"+k+"="+v)
		}
	}
	return args
}

// Spec parses sim flags the way sumi sim does.
func Spec(args []string) (sim.Spec, error) {
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	spec := sim.Flags(fs)
	if err := fs.Parse(args); err != nil {
		return sim.Spec{}, err
	}
	if fs.NArg() > 0 {
		return sim.Spec{}, errArgs(fs.Args())
	}
	return spec(), nil
}

type errArgs []string

func (e errArgs) Error() string { return "unexpected arguments: " + strings.Join(e, " ") }

// SimChart is GET /chart/sim?<sim flags>: the estimate's throughput over
// virtual time, with sumi sim's report as the subtitle.
func SimChart() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := Spec(Args(r.URL.Query()))
		if err != nil {
			http.Error(w, "sim: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.Every = Every
		res, err := sim.Transfer(s)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		var rep strings.Builder
		sim.Report(&rep, s, res)
		at, mbit := res.Throughput()
		x := make([]float64, len(at))
		for i, t := range at {
			x[i] = t.Seconds()
		}
		c := charts.Line("", "sim: estimated throughput", strings.TrimSpace(rep.String()), "s (virtual)", "Mbit/s",
			charts.Series{Name: "throughput", X: x, Y: mbit})
		charts.Write(w, c)
	})
}
