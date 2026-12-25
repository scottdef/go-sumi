//go:build goexperiment.synctest

package netpane

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"sumi/internal/preview"
	"sumi/internal/root"
	"sumi/internal/sim"
)

// T3.6's Accept: 1 HTML, 2 CSS, 3 JS and 4 images through the real preview
// handler, against a hand calculation. The link: 8 Mbit/s (1 byte/µs),
// 50 ms one way, a window larger than any file.
//
//	   0 ms  handshake (one RTT) on connection 1
//	 100     GET / (index.html) leaves; arrives 150
//	 150–200 50,000 B of HTML on the wire; last byte in at 250   → document at 250 ms
//	 250     connection 1 asks for a.css (25 kB); connections 2–6 start handshakes
//	 300–325 a.css on the wire; in at 375; connection 1 asks for the next asset
//	 350     connections 2–6 send b.css, 1.js, 2.js, 3.js, 1.png; they arrive at 400
//	 400     the wire is never idle again: 825,000 B left, 825 ms
//	1225     the last byte leaves; it arrives at 1275              → page at 1275 ms
//
// Response headers add a few hundred bytes per file (well under 1%).
func TestPageLoadByHand(t *testing.T) {
	dir := t.TempDir()
	files := map[string]int{"index.html": 50000, "a.css": 25000, "b.css": 25000, "1.js": 100000, "2.js": 100000, "3.js": 100000,
		"1.png": 125000, "2.png": 125000, "3.png": 125000, "4.png": 125000}
	for n, size := range files {
		os.WriteFile(filepath.Join(dir, n), bytes.Repeat([]byte("x"), size), 0o644)
	}
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	pv := preview.New(r, "127.0.0.1:5001", "http://127.0.0.1:5000")
	res, err := sim.PageLoad(sim.Page{Latency: 50 * time.Millisecond, BitsPerSec: 8e6, Window: 1 << 20, Handler: pv, Host: "127.0.0.1:5001",
		Doc: "/", Assets: []string{"/a.css", "/b.css", "/1.js", "/2.js", "/3.js", "/1.png", "/2.png", "/3.png", "/4.png"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, code := range res.Status {
		if code != 200 {
			t.Fatalf("status %d of request %d", code, i)
		}
	}
	within := func(what string, got, want time.Duration) {
		if d := float64(got-want) / float64(want); d < -0.02 || d > 0.02 {
			t.Errorf("%s: %v, by hand %v (%+.2f%%)", what, got, want, 100*d)
		} else {
			t.Logf("%s: %v, by hand %v (%+.2f%%)", what, got, want, 100*d)
		}
	}
	within("document", res.Doc, 250*time.Millisecond)
	within("a.css", res.Assets[0], 375*time.Millisecond)
	within("page", res.Virtual, 1275*time.Millisecond)
	if res.Bytes < 850000+50000 {
		t.Errorf("delivered %d bytes", res.Bytes)
	}
	t.Logf("delivered %d B; cost real %v, cpu %v, alloc %d KiB", res.Bytes, res.Real, res.CPU, res.Alloc>>10)

	// The same page twice agrees to the microsecond. Not to the nanosecond:
	// five requests land at the same virtual instant, their order on the wire
	// can differ between runs, and each frame's serialization time rounds to
	// a whole nanosecond.
	again, _ := sim.PageLoad(sim.Page{Latency: 50 * time.Millisecond, BitsPerSec: 8e6, Window: 1 << 20, Handler: pv, Host: "127.0.0.1:5001",
		Doc: "/", Assets: []string{"/a.css", "/b.css", "/1.js", "/2.js", "/3.js", "/1.png", "/2.png", "/3.png", "/4.png"}})
	if d := again.Virtual - res.Virtual; again.Doc != res.Doc || d < -10*time.Microsecond || d > 10*time.Microsecond {
		t.Errorf("rerun: %v/%v, first %v/%v", again.Doc, again.Virtual, res.Doc, res.Virtual)
	}
	// The replay leaves the preview's loaded sets alone.
	if s := pv.Sessions(); len(s) != 0 {
		t.Errorf("replay recorded sessions %v", s)
	}
}

// The pane replays the preview frame's last page over every profile.
func TestPaneLoad(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "site"), 0o755)
	os.WriteFile(filepath.Join(dir, "site/index.html"), bytes.Repeat([]byte("h"), 20000), 0o644)
	os.WriteFile(filepath.Join(dir, "site/s.css"), bytes.Repeat([]byte("c"), 30000), 0o644)
	os.WriteFile(filepath.Join(dir, "site/m.js"), bytes.Repeat([]byte("j"), 60000), 0o644)
	r, _ := root.Open(dir)
	defer r.Close()
	pv := preview.New(r, "127.0.0.1:5001", "http://127.0.0.1:5000")
	p := &Pane{Tunnels: &Tunnels{}, Upstream: "127.0.0.1:5001", Preview: pv}

	if body := serve(p, "GET", "/net", "").Body.String(); !strings.Contains(body, "Open an .html or .md file in the preview first") {
		t.Fatalf("no page yet, but the pane offers an estimate")
	}
	// A frame loads site/ and its two assets, as the browser would.
	req := httptest.NewRequest("GET", "http://127.0.0.1:5001/site/?_sumi=s1", nil)
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	pv.ServeHTTP(httptest.NewRecorder(), req)
	for _, a := range []string{"/site/s.css", "/site/m.js"} {
		req := httptest.NewRequest("GET", "http://127.0.0.1:5001"+a, nil)
		req.Header.Set("Referer", "http://127.0.0.1:5001/site/?_sumi=s1")
		pv.ServeHTTP(httptest.NewRecorder(), req)
	}
	if got := pv.Loaded("s1"); len(got) != 3 {
		t.Fatalf("loaded %v", got)
	}
	body := serve(p, "GET", "/net", "").Body.String()
	if !strings.Contains(body, "<code>site/index.html</code> and the 2 file(s) it loaded") || strings.Contains(body, `id="loads"`) {
		t.Fatalf("page description:\n%s", body)
	}
	body = serve(p, "GET", "/net?load=1", "").Body.String()
	rows := regexp.MustCompile(`<tr><td>([^<]+)</td><td>([^<]+)</td><td>([^<]+)</td><td>([^<]*)</td></tr>`).FindAllStringSubmatch(body, -1)
	if len(rows) != len(Profiles) {
		t.Fatalf("%d rows:\n%s", len(rows), body)
	}
	var prev time.Duration
	for i, row := range rows {
		page, err := time.ParseDuration(row[3])
		if row[1] != Profiles[i].Name || err != nil || row[4] != "" || page <= prev {
			t.Errorf("row %v (slower profiles should take longer)", row[1:])
		}
		prev = page
	}
	// 3G by hand: 1.6 Mbit/s is 200 B/ms, 150 ms one way.
	//    0–300  handshake; the request arrives at 450; 20,000 B on the wire 450–550; in at 700  → document 700 ms
	//  700      connection 1 asks for s.css (arrives 850); connection 2 handshakes until 1000, asks for m.js (arrives 1150)
	//  850–1000 s.css's 30,000 B; 1150–1450 m.js's 60,000 B; its last byte arrives at 1600   → page 1600 ms
	t.Logf("estimates: %v", rows)
	for col, want := range map[int]time.Duration{2: 700 * time.Millisecond, 3: 1600 * time.Millisecond} {
		if got, _ := time.ParseDuration(rows[3][col]); got < want || got > want+want/50 {
			t.Errorf("3G column %d: %v, by hand %v", col, got, want)
		}
	}
	if s := pv.Loaded("s1"); len(s) != 3 {
		t.Errorf("the replay changed the loaded set: %v", s)
	}
}
