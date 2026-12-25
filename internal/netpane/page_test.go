package netpane

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"sumi/internal/hub"
)

func serve(p *Pane, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	p.Handler().ServeHTTP(w, r)
	return w
}

// The net.js budget: the pane is a page of its own so sumi.js keeps its 600.
func TestBudget(t *testing.T) {
	b, _ := files.ReadFile("net.js")
	if n := bytes.Count(b, []byte("\n")); n > 200 {
		t.Errorf("net.js is %d lines, budget 200", n)
	}
}

func TestPage(t *testing.T) {
	p := &Pane{Tunnels: &Tunnels{}, Upstream: "127.0.0.1:5001"}
	w := serve(p, "GET", "/net", "")
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, `id="report"`) || strings.Contains(body, `id="live"`) {
		t.Fatalf("%d: a fresh page runs nothing and charts nothing\n%s", w.Code, body)
	}
	for _, want := range []string{
		`<option data-mbit="1000" data-latency="1ms">LAN</option>`, `<option data-mbit="50" data-latency="5ms">Wi-Fi</option>`,
		`<option data-mbit="20" data-latency="40ms">4G</option>`, `<option data-mbit="1.6" data-latency="150ms">3G</option>`,
		`name="mbit" value="10"`, `name="latency" value="50ms"`, `name="clients" value="1"`, `name="mib" value="10"`,
		`name="to" value="127.0.0.1:5001"`, `<script src="/echarts.min.js">`, `<script src="/net/net.js" defer>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "default-src 'none'; script-src 'self';") || !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Errorf("CSP %q", csp)
	}
	// Values come back escaped into the form.
	if w := serve(p, "GET", "/net?mbit=%22%3E%3Cb%3E", ""); strings.Contains(w.Body.String(), `"><b>`) {
		t.Errorf("unescaped value in the form")
	}
	for _, a := range []string{"/net/net.js", "/net/net.css"} {
		if w := serve(p, "GET", a, ""); w.Code != 200 || w.Header().Get("ETag") == "" {
			t.Errorf("%s: %d", a, w.Code)
		}
	}
	if w := serve(p, "GET", "/net/net.html", ""); w.Code != 404 {
		t.Errorf("the template is served: %d", w.Code)
	}
}

func TestTunnels(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "through "+r.URL.Path) }))
	defer up.Close()
	events := make(chan hub.Event, 16)
	ts := &Tunnels{Send: func(e hub.Event) { events <- e }}
	p := &Pane{Tunnels: ts}
	defer ts.Close()
	to := strings.TrimPrefix(up.URL, "http://")

	// listen= is ignored: the pane binds 127.0.0.1, and only a port is taken from the form.
	w := serve(p, "POST", "/net/tunnel", url.Values{"to": {to}, "mbit": {"50"}, "latency": {"5ms"}, "port": {""}, "listen": {"0.0.0.0:0"}}.Encode())
	m := regexp.MustCompile(`^tunnel 1 (127\.0\.0\.1:\d+) → ` + regexp.QuoteMeta(to) + ` at 50 Mbit/s · 5ms one-way · window 256 KiB\n$`).FindStringSubmatch(w.Body.String())
	if w.Code != 201 || m == nil {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	resp, err := http.Get("http://" + m[1] + "/x")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "through /x" {
		t.Fatalf("through the tunnel: %q", b)
	}
	select {
	case e := <-events:
		f := strings.Fields(e.Data)
		if e.Name != "net" || len(f) != 4 || f[0] != "1" || f[2] == "0" || f[3] == "0" {
			t.Errorf("meter event %+v", e)
		}
	case <-time.After(3 * Tick):
		t.Fatal("no meter event")
	}
	page := serve(p, "GET", "/net", "").Body.String()
	if !strings.Contains(page, `<tr data-id="1">`) || !strings.Contains(page, `id="live"`) {
		t.Errorf("page lacks the tunnel row or the live chart")
	}

	for body, want := range map[string]int{
		url.Values{"to": {"nowhere"}}.Encode():             400,
		url.Values{"to": {to}, "port": {"70000"}}.Encode(): 400,
		url.Values{"to": {to}, "port": {"x"}}.Encode():     400,
		url.Values{"to": {to}, "mbit": {"fast"}}.Encode():  400,
		url.Values{"to": {":80"}}.Encode():                 400,
		url.Values{"to": {to}, "latency": {"3"}}.Encode():  400,
	} {
		if w := serve(p, "POST", "/net/tunnel", body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for range MaxTunnels - 1 {
		if _, err := ts.Start(0, to, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ts.Start(0, to, nil); err == nil || !strings.Contains(err.Error(), "stop one first") {
		t.Errorf("tunnel %d: %v", MaxTunnels+1, err)
	}
	if w := serve(p, "POST", "/net/tunnel/stop", "id=1"); w.Code != 204 {
		t.Errorf("stop: %d", w.Code)
	}
	if _, err := http.Get("http://" + m[1] + "/x"); err == nil {
		t.Errorf("a stopped tunnel still answers")
	}
	for body, want := range map[string]int{"id=1": 404, "id=x": 400} {
		if w := serve(p, "POST", "/net/tunnel/stop", body); w.Code != want {
			t.Errorf("stop %s: %d", body, w.Code)
		}
	}
	ts.Close()
	if n := len(ts.List()); n != 0 {
		t.Errorf("%d tunnels after Close", n)
	}
}
