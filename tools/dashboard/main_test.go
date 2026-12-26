package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"html"
	"regexp"
	"strings"
	"testing"

	sumicharts "sumi/internal/charts"
)

const hist = `2026-12-20T10:00:00Z,aaaaaaa1111111111111111111111111111111aa,sumi-linux-amd64,10485760,16777216,ok
2026-12-20T10:00:00Z,aaaaaaa1111111111111111111111111111111aa,rss/idle-VmRSS,8388608,12582912,ok
2026-12-21T10:00:00Z,bbbbbbb2222222222222222222222222222222bb,sumi-linux-amd64,11534336,16777216,ok
2026-12-21T10:00:00Z,bbbbbbb2222222222222222222222222222222bb,sumi-glass-linux-amd64,13631488,20971520,ok
2026-12-21T10:00:00Z,bbbbbbb2222222222222222222222222222222bb,rss/idle-VmRSS,9437184,12582912,ok
2026-12-21T10:00:00Z,bbbbbbb2222222222222222222222222222222bb,cpu/idle-CPU-over-10s,0,1,ok
not,a,row
2026-12-21T10:00:00Z,BAD,sumi-linux-amd64,1,2,ok
2026-12-21T10:00:00Z,ccccccc3333333333333333333333333333333cc,sumi-linux-amd64,-1,2,ok
2026-12-21T10:00:00Z,ccccccc3333333333333333333333333333333cc,<script>,1,2,ok
2026-12-21T10:00:00Z,ccccccc3333333333333333333333333333333cc,x,1,2,maybe
2026-12-22T09:00:00Z,bbbbbbb2222222222222222222222222222222bb,rss/idle-VmRSS,9961472,12582912,ok
`

func TestParse(t *testing.T) {
	h, err := parse(strings.NewReader(hist))
	if err != nil {
		t.Fatal(err)
	}
	if len(h.commits) != 2 || h.commits[0].sha[:7] != "aaaaaaa" || h.skipped != 5 {
		t.Fatalf("%d commits, %d skipped", len(h.commits), h.skipped)
	}
	b := h.commits[1]
	if b.rows["rss/idle-VmRSS"].value != 9961472 || b.when.Day() != 22 {
		t.Errorf("a re-run's rows must win: %+v at %v", b.rows["rss/idle-VmRSS"], b.when)
	}
	if strings.Join(h.names, " ") != "cpu/idle-CPU-over-10s rss/idle-VmRSS sumi-glass-linux-amd64 sumi-linux-amd64" {
		t.Errorf("names %v", h.names)
	}
	if _, err := parse(strings.NewReader("")); err != nil {
		t.Errorf("empty: %v", err)
	}
}

func page(t *testing.T, in string) string {
	t.Helper()
	h, err := parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := render(&b, h); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRender(t *testing.T) {
	p := page(t, hist)
	// Self-contained: nothing is fetched; the script is inline. (Outside
	// echarts.min.js, whose own code mentions src.)
	if m := regexp.MustCompile(`(?i)\s(src|href)=`).FindString(strings.Replace(p, sumicharts.Source(), "", 1)); m != "" {
		t.Errorf("page references %q", m)
	}
	if !strings.Contains(p, sumicharts.Source()) || !strings.Contains(p, "Apache Software Foundation") {
		t.Errorf("echarts.min.js or its NOTICE missing")
	}
	// The CSP names exactly the inline scripts, by hash.
	csp := regexp.MustCompile(`<meta http-equiv="Content-Security-Policy" content="([^"]*)">`).FindStringSubmatch(p)
	if csp == nil {
		t.Fatal("no CSP")
	}
	policy := html.UnescapeString(csp[1]) // as the browser reads the attribute
	scripts := inline.FindAllStringSubmatch(p, -1)
	if len(scripts) != 3 { // echarts.min.js, two charts
		t.Fatalf("%d inline scripts", len(scripts))
	}
	for _, s := range scripts {
		sum := sha256.Sum256([]byte(s[1]))
		if !strings.Contains(policy, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Errorf("script %.40q not in the CSP", s[1])
		}
	}
	if scripts := strings.SplitN(strings.SplitN(policy, "script-src", 2)[1], ";", 2)[0]; strings.Contains(scripts, "'unsafe-") || strings.Contains(scripts, "'self'") {
		t.Errorf("script-src admits more than the hashes: %s", scripts)
	}
	if strings.Count(p, "<script") != 3 {
		t.Errorf("%d script tags", strings.Count(p, "<script"))
	}
	text := html.UnescapeString(p)
	for _, want := range []string{
		`"gate 16 MiB"`, `"gate 20 MiB"`, `"gate 12 MiB"`, // each gate, once
		`["aaaaaaa","bbbbbbb"]`, // commits on the x axis
		`"value":"-"`,           // glass has no row for aaaaaaa: a gap
		`<td>sumi-linux-amd64</td><td class="n">11.00 MiB</td><td class="n">16.00 MiB</td><td class="n">69%</td><td>+10.0% since aaaaaaa</td>`,
		`<td>cpu/idle-CPU-over-10s</td><td class="n">0 ticks</td>`,
		"2 commits, 20 Dec 2026 to 22 Dec 2026",
		`"yAxis":[{"name":"MiB","type":"value","max":22}]`, // the axis reaches the 20 MiB gate
	} {
		if !strings.Contains(text, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if strings.Count(p, `"gate 16 MiB"`) != 1 {
		t.Errorf("the 16 MiB gate drawn %d times", strings.Count(p, `"gate 16 MiB"`))
	}
	if p != page(t, hist) {
		t.Error("two renders differ: record-budget.sh would commit noise")
	}
}

func TestOver(t *testing.T) {
	p := page(t, "2026-12-20T10:00:00Z,aaaaaaa,sumi-linux-amd64,20000000,16777216,OVER\n")
	if !strings.Contains(p, `<tr class="over"><td>sumi-linux-amd64</td>`) {
		t.Error("a breach isn't marked")
	}
}

func TestEmpty(t *testing.T) {
	h, _ := parse(strings.NewReader("junk\n"))
	if err := render(&bytes.Buffer{}, h); err == nil {
		t.Error("rendered a page with no rows")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(hist))
	f.Add([]byte("\"a\nb\",c\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		h, err := parse(bytes.NewReader(b))
		if err != nil || len(h.commits) == 0 {
			return
		}
		var out bytes.Buffer
		if err := render(&out, h); err != nil {
			t.Fatal(err)
		}
		for _, n := range h.names {
			if strings.ContainsAny(n, "<>\"'&") {
				t.Fatalf("name %q passed the filter", n)
			}
		}
	})
}
