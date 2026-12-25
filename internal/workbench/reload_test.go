package workbench

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type bench struct {
	base, preview string
	c             *http.Client
	cancel        func()
}

// start runs the workbench on dir in-process and completes the handshake.
func start(t *testing.T, dir string) *bench {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir()) // the discovery file goes here, not in the real one
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{Dir: dir, NoOpen: true, Version: "test", Out: pw, Err: io.Discard})
		pw.Close()
	}()
	re := regexp.MustCompile(`^http://127\.0\.0\.1:\d+/\?t=[A-Z2-7]{26}$`)
	sc := bufio.NewScanner(pr)
	url := ""
	for url == "" && sc.Scan() {
		if re.MatchString(sc.Text()) {
			url = sc.Text()
		}
	}
	go io.Copy(io.Discard, pr)
	if url == "" {
		t.Fatal("no URL printed")
	}
	jar, _ := cookiejar.New(nil)
	b := &bench{base: url[:strings.Index(url, "/?")], c: &http.Client{Jar: jar}}
	b.cancel = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(ShutdownWait + time.Second):
			t.Error("Run did not return")
		}
	}
	t.Cleanup(b.cancel)
	if resp, err := b.c.Get(url); err != nil || resp.StatusCode != 200 {
		t.Fatalf("handshake: %v", err)
	}
	info := b.text(t, "GET", b.base+"/api/info", "", nil)
	if _, err := fmt.Sscanf(info, "preview %s\n", &b.preview); err != nil {
		t.Fatalf("info %q: %v", info, err)
	}
	return b
}

func (b *bench) do(t *testing.T, method, url, body string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if method != "GET" && method != "HEAD" {
		req.Header.Set("X-Sumi", "1")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := b.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func (b *bench) text(t *testing.T, method, url, body string, hdr map[string]string) string {
	t.Helper()
	resp := b.do(t, method, url, body, hdr)
	defer resp.Body.Close()
	s, _ := io.ReadAll(resp.Body)
	return string(s)
}

// events subscribes to /events and returns a channel of "name data" lines.
func (b *bench) events(t *testing.T) <-chan string {
	t.Helper()
	resp := b.do(t, "GET", b.base+"/events", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/events: %d", resp.StatusCode)
	}
	ch := make(chan string, 256)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		name := ""
		for sc.Scan() {
			l := sc.Text()
			switch {
			case strings.HasPrefix(l, "event: "):
				name = l[7:]
			case strings.HasPrefix(l, "data: "):
				ch <- name + " " + l[6:]
			}
		}
	}()
	return ch
}

// frame loads a page in the preview as an iframe navigation would.
func (b *bench) frame(t *testing.T, target, sid string, sub ...string) {
	t.Helper()
	page := b.preview + target + sep(target) + "_sumi=" + sid
	resp := b.do(t, "GET", page, "", map[string]string{"Sec-Fetch-Dest": "iframe"})
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	for _, s := range sub {
		resp := b.do(t, "GET", b.preview+"/"+s, "", map[string]string{"Referer": page})
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

func sep(u string) string {
	if strings.Contains(u, "?") {
		return "&"
	}
	return "?"
}

// waitFor reads events until want arrives, and returns the others it saw.
func waitFor(t *testing.T, ch <-chan string, want string, limit time.Duration) (time.Duration, []string) {
	t.Helper()
	t0 := time.Now()
	var seen []string
	timeout := time.After(limit)
	for {
		select {
		case e := <-ch:
			if e == want {
				return time.Since(t0), seen
			}
			seen = append(seen, e)
		case <-timeout:
			t.Fatalf("no %q within %v (saw %v)", want, limit, seen)
		}
	}
}

// TestSaveToReload is the P2 timing gate (PLAN §7: "Markdown edits show
// ≤ 100 ms after save on 2 cores"): from the save's 204 to the reload
// event for the page that loaded the file, within 100 ms, for the page's
// own file and for a stylesheet it loaded. Another session's page is left
// alone. The PUT itself (an fsync'd write) is logged, not gated: under
// disk contention from other tests it alone can take 100+ ms.
func TestSaveToReload(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# a\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "site"), 0o755)
	os.WriteFile(filepath.Join(dir, "site", "index.html"), []byte(`<link rel=stylesheet href=s.css><p>hi`), 0o644)
	os.WriteFile(filepath.Join(dir, "site", "s.css"), []byte("p{}"), 0o644)
	os.WriteFile(filepath.Join(dir, "other.html"), []byte("<p>other"), 0o644)
	b := start(t, dir)
	ev := b.events(t)
	b.frame(t, "/a.md?render", "md")
	b.frame(t, "/site/index.html", "site", "site/s.css")
	b.frame(t, "/other.html", "idle")

	var after, total, puts []time.Duration
	for i := range 20 {
		file, sid := "a.md", "md"
		if i%2 == 1 {
			file, sid = "site/s.css", "site"
		}
		etag := b.do(t, "HEAD", b.base+"/f/"+file, "", nil).Header.Get("ETag")
		t0 := time.Now()
		resp := b.do(t, "PUT", b.base+"/f/"+file, fmt.Sprintf("/* %d */\n", i), map[string]string{"If-Match": etag})
		resp.Body.Close()
		saved := time.Now()
		if resp.StatusCode != 204 {
			t.Fatalf("save %s: %d", file, resp.StatusCode)
		}
		_, seen := waitFor(t, ev, "reload "+sid, time.Second)
		now := time.Now()
		after, total, puts = append(after, now.Sub(saved)), append(total, now.Sub(t0)), append(puts, saved.Sub(t0))
		if !slices.Contains(seen, "fs "+file) {
			t.Errorf("save %d: no fs event for %s before the reload (saw %v)", i, file, seen)
		}
		if slices.Contains(seen, "reload idle") {
			t.Errorf("an unrelated page was reloaded")
		}
		time.Sleep(2 * Coalesce) // let the batch close so each save is timed on its own
		for len(ev) > 0 {
			if e := <-ev; e == "reload idle" {
				t.Errorf("an unrelated page was reloaded")
			}
		}
	}
	for _, d := range [][]time.Duration{after, total, puts} {
		slices.Sort(d)
	}
	t.Logf("20 saves, GOMAXPROCS=2, coalescing %v: saved → reload median %v, worst %v; PUT median %v, worst %v; PUT start → reload worst %v",
		Coalesce, after[10], after[19], puts[10], puts[19], total[19])
	if after[19] > 100*time.Millisecond {
		t.Errorf("worst saved → reload %v, budget 100ms", after[19])
	}
}

// The preview origin and the UI's events stay behind their own rules.
func TestPreviewOrigin(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# a\n"), 0o644)
	b := start(t, dir)
	resp, err := http.Get(b.base + "/events") // no cookie
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("/events without the session: %d", resp.StatusCode)
	}
	resp = b.do(t, "GET", b.base+"/", "", nil)
	resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.HasSuffix(csp, "; frame-src 'self' "+b.preview) {
		t.Errorf("UI CSP %q", csp)
	}
	resp = b.do(t, "GET", b.preview+"/a.md?render", "", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `data-ui="`+b.base+`"`) || resp.Header.Get("Content-Security-Policy") != "frame-ancestors "+b.base {
		t.Errorf("preview page: %q, CSP %q", body, resp.Header.Get("Content-Security-Policy"))
	}
	resp = b.do(t, "PUT", b.preview+"/a.md", "x", nil)
	resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Errorf("PUT to the preview: %d", resp.StatusCode)
	}
	// The preview origin can't use the UI's API: no cookie of its own, and
	// a browser sends the UI's cookie only to the UI's origin.
	resp, _ = http.Get(b.preview + "/api/ls")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("preview /api/ls: %d (it is just a missing file there)", resp.StatusCode)
	}
}
