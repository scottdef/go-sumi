package md

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type example struct {
	Markdown, HTML, Section string
	Example                 int
}

func loadSpec(t testing.TB) []example {
	b, err := os.ReadFile("testdata/spec.json")
	if err != nil {
		t.Fatal(err)
	}
	var ex []example
	if err := json.Unmarshal(b, &ex); err != nil {
		t.Fatal(err)
	}
	return ex
}

func readBaseline(t *testing.T) map[string]int {
	f, err := os.Open("testdata/baseline.txt")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	defer f.Close()
	m := map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if ln := sc.Text(); ln != "" && !strings.HasPrefix(ln, "#") {
			sec, n, _ := strings.Cut(ln, "\t")
			pass, _, _ := strings.Cut(n, "/")
			m[sec], _ = strconv.Atoi(pass)
		}
	}
	return m
}

// TestSpec runs every CommonMark example. It fails if any section passes
// fewer examples than testdata/baseline.txt records, or if the total pass
// rate drops below 90%. MD_BASELINE=write records the current counts.
func TestSpec(t *testing.T) {
	ex := loadSpec(t)
	pass, total := map[string]int{}, map[string]int{}
	var order []string
	failed := 0
	for _, e := range ex {
		if total[e.Section] == 0 {
			order = append(order, e.Section)
		}
		total[e.Section]++
		if got := String(e.Markdown, Options{}); got == e.HTML {
			pass[e.Section]++
		} else {
			failed++
			if testing.Verbose() && os.Getenv("MD_SHOW") != "" {
				t.Logf("example %d (%s):\n--- md\n%s--- want\n%s--- got\n%s", e.Example, e.Section, e.Markdown, e.HTML, got)
			}
		}
	}
	base := readBaseline(t)
	var b strings.Builder
	b.WriteString("# CommonMark 0.31.2 examples passed per section (TestSpec fails on any drop)\n")
	for _, s := range order {
		fmt.Fprintf(&b, "%s\t%d/%d\n", s, pass[s], total[s])
		if pass[s] < base[s] {
			t.Errorf("%s: %d/%d pass, baseline %d", s, pass[s], total[s], base[s])
		}
	}
	all := len(ex) - failed
	t.Logf("CommonMark spec: %d/%d examples pass (%.1f%%)", all, len(ex), 100*float64(all)/float64(len(ex)))
	if float64(all) < 0.9*float64(len(ex)) {
		t.Errorf("pass rate %.1f%% under 90%%", 100*float64(all)/float64(len(ex)))
	}
	if os.Getenv("MD_BASELINE") == "write" {
		if err := os.WriteFile("testdata/baseline.txt", []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if testing.Verbose() {
		keys := make([]string, 0, len(order))
		for _, s := range order {
			if pass[s] < total[s] {
				keys = append(keys, fmt.Sprintf("%3d/%-3d %s", pass[s], total[s], s))
			}
		}
		sort.Strings(keys)
		t.Logf("sections with failures:\n%s", strings.Join(keys, "\n"))
	}
}
