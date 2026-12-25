package netpane

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"flag"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"sumi/internal/charts"
	"sumi/internal/sim"
)

// Profile is a named link preset; its values are sumi sim flag values.
type Profile struct{ Name, Mbit, Latency string }

// Profiles are the pane's presets (TASKS T3.5).
var Profiles = []Profile{
	{"LAN", "1000", "1ms"},
	{"Wi-Fi", "50", "5ms"},
	{"4G", "20", "40ms"},
	{"3G", "1.6", "150ms"},
}

//go:embed net.html net.js net.css
var files embed.FS

var page = template.Must(template.ParseFS(files, "net.html"))

type asset struct {
	body []byte
	etag string
}

var assets = func() map[string]asset {
	m := map[string]asset{}
	for _, n := range []string{"net.js", "net.css"} {
		b, _ := files.ReadFile(n)
		sum := sha256.Sum256(b)
		m[n] = asset{b, `"` + hex.EncodeToString(sum[:8]) + `"`}
	}
	return m
}()

// Pane serves the Network pane under /net: the page (GET /net), its two
// assets, and POST /net/tunnel and /net/tunnel/stop. upstream is the
// tunnel form's default target (the preview origin's host:port). Mount it
// behind guard.Wrap, which holds every POST to X-Sumi.
type Pane struct {
	Tunnels  *Tunnels
	Upstream string
	Preview  Source // for the page-load estimate; nil hides it
}

func (p *Pane) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /net", p.page)
	m.HandleFunc("GET /net/{asset}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("asset")
		a, ok := assets[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		ct := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			ct = "text/css; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("ETag", a.etag)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.body))
	})
	m.HandleFunc("POST /net/tunnel", p.start)
	m.HandleFunc("POST /net/tunnel/stop", p.stop)
	return m
}

// defaults are a FlagSet's flag values as given, else as defaulted.
func defaults(add func(*flag.FlagSet), q url.Values) map[string]string {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	add(fs)
	v := map[string]string{}
	fs.VisitAll(func(f *flag.Flag) {
		v[f.Name] = f.DefValue
		if s := q.Get(f.Name); s != "" {
			v[f.Name] = s
		}
	})
	return v
}

func (p *Pane) page(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := struct {
		Profiles            []Profile
		Sim, Link           map[string]string
		Err, Report, To     string
		SimChart, LiveChart template.HTML
		Tunnels             []*Tunnel
		Load                *Load
	}{
		Profiles: Profiles,
		Sim:      defaults(func(fs *flag.FlagSet) { sim.Flags(fs) }, q),
		Link:     defaults(func(fs *flag.FlagSet) { sim.LinkFlags(fs) }, nil),
		To:       p.Upstream,
		Tunnels:  p.Tunnels.List(),
	}
	d.Load = estimateLoad(p.Preview, p.Upstream, q.Has("load"), q.Has("measure"))
	if q.Has("run") {
		q.Del("run")
		d.Report, d.SimChart, d.Err = estimate(q)
	}
	if len(d.Tunnels) > 0 {
		d.LiveChart = charts.Snippet(charts.Line("live", "tunnel throughput", "measured each second, on the wall clock", "s", "Mbit/s"))
	}
	var b bytes.Buffer
	if err := page.Execute(&b, d); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	charts.Send(w, b.Bytes(), "")
}

// estimate runs sim for the query's flags: the report sumi sim would
// print, and the throughput chart.
func estimate(q url.Values) (report string, chart template.HTML, err string) {
	s, e := Spec(Args(q))
	if e != nil {
		return "", "", "sim: " + e.Error()
	}
	s.Every = Every
	res, e := sim.Transfer(s)
	if e != nil {
		return "", "", e.Error()
	}
	var b strings.Builder
	sim.Report(&b, s, res)
	at, mbit := res.Throughput()
	x := make([]float64, len(at))
	for i, t := range at {
		x[i] = t.Seconds()
	}
	return b.String(), charts.Snippet(charts.Line("estimate", "estimated throughput", "over virtual time", "s (virtual)", "Mbit/s",
		charts.Series{Name: "throughput", X: x, Y: mbit})), ""
}

func (p *Pane) start(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f := r.PostForm
	port := 0
	if v := f.Get("port"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			http.Error(w, "port: want a number", http.StatusBadRequest)
			return
		}
		port = n
	}
	var args []string
	for _, k := range []string{"mbit", "latency", "window"} {
		if v := f.Get(k); v != "" {
			args = append(args, "-"+k+"="+v)
		}
	}
	t, err := p.Tunnels.Start(port, f.Get("to"), args)
	if err != nil {
		http.Error(w, strings.TrimPrefix(err.Error(), "netpane: "), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	io.WriteString(w, "tunnel "+strconv.Itoa(t.ID)+" "+t.Listen+" → "+t.To+" at "+t.Rate()+"\n")
}

func (p *Pane) stop(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	id, err := strconv.Atoi(r.FormValue("id"))
	if err == nil {
		err = p.Tunnels.Stop(id)
	}
	switch {
	case errors.Is(err, ErrNoTunnel):
		http.Error(w, "no such tunnel", http.StatusNotFound)
	case err != nil:
		http.Error(w, "id: want a number", http.StatusBadRequest)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
