//go:build goexperiment.synctest

package netpane

import (
	"bytes"
	"net/http/httptest"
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
