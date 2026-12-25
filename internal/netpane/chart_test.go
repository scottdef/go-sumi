//go:build goexperiment.synctest

package netpane

import (
	"bytes"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sumi/internal/sim"
)

// The chart's subtitle is sumi sim's report for the same flags, line for
// line apart from the cost (host-dependent).
func TestSimChart(t *testing.T) {
	w := httptest.NewRecorder()
	SimChart().ServeHTTP(w, httptest.NewRequest("GET", "/chart/sim?mbit=20&latency=120ms&window=512&clients=8&mib=50", nil))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	s, _ := Spec([]string{"-mbit=20", "-latency=120ms", "-window=512", "-clients=8", "-mib=50"})
	r, err := sim.Transfer(s)
	if err != nil {
		t.Fatal(err)
	}
	var rep bytes.Buffer
	sim.Report(&rep, s, r)
	for _, line := range strings.Split(rep.String(), "\n")[:4] {
		if !strings.Contains(w.Body.String(), strings.ReplaceAll(line, "\n", `\n`)) {
			t.Errorf("chart lacks %q", line)
		}
	}
	if !strings.Contains(rep.String(), "estimate  2m48.013s") {
		t.Errorf("not the plan's reference estimate:\n%s", rep.String())
	}
	for q, code := range map[string]int{"mbit=x": 400, "clients=1000&window=1024": 422} {
		w := httptest.NewRecorder()
		SimChart().ServeHTTP(w, httptest.NewRequest("GET", "/chart/sim?"+q, nil))
		if w.Code != code {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
}

// T3.5's Accept: the pane's estimate is sumi sim's, for the same flags.
func TestPaneMatchesSim(t *testing.T) {
	p := &Pane{Tunnels: &Tunnels{}}
	w := httptest.NewRecorder()
	p.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/net?run=1&mbit=1.6&latency=150ms&window=256&clients=3&mib=2", nil))
	got := regexp.MustCompile(`(?s)<pre id="report">(.*?)</pre>`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || got == nil {
		t.Fatalf("%d, no report:\n%s", w.Code, w.Body)
	}
	s, _ := Spec([]string{"-mbit=1.6", "-latency=150ms", "-window=256", "-clients=3", "-mib=2"})
	r, _ := sim.Transfer(s)
	var want bytes.Buffer
	sim.Report(&want, s, r)
	g, wl := strings.Split(got[1], "\n"), strings.Split(want.String(), "\n")
	if len(g) != len(wl) || !slices.Equal(g[:4], wl[:4]) || !strings.HasPrefix(g[4], "cost      real ") {
		t.Errorf("pane:\n%s\nsumi sim:\n%s", got[1], want.String())
	}
	if !strings.Contains(w.Body.String(), `id="estimate"`) || strings.Count(w.Header().Get("Content-Security-Policy"), "'sha256-") != 1 {
		t.Errorf("estimate chart or its CSP hash missing")
	}
	if !strings.Contains(w.Body.String(), `name="mbit" value="1.6"`) {
		t.Errorf("the form does not keep the flags it ran")
	}
	w = httptest.NewRecorder()
	p.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/net?run=1&clients=0", nil))
	if !strings.Contains(w.Body.String(), `<pre class="bad">`) {
		t.Errorf("a refused spec shows no error")
	}
}
