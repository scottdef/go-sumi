package netpane

import (
	"net/url"
	"slices"
	"testing"
	"time"
)

func TestSpec(t *testing.T) {
	q, _ := url.ParseQuery("window=512&mbit=20&latency=120ms&clients=8&mib=50")
	args := Args(q)
	if want := []string{"-clients=8", "-latency=120ms", "-mbit=20", "-mib=50", "-window=512"}; !slices.Equal(args, want) {
		t.Fatalf("args %v", args)
	}
	s, err := Spec(args)
	if err != nil || s.BitsPerSec != 20e6 || s.Latency != 120*time.Millisecond || s.Window != 512<<10 || s.Clients != 8 || s.Size != 50<<20 {
		t.Fatalf("%+v %v", s, err)
	}
	if s, _ := Spec(nil); s.BitsPerSec != 10e6 || s.Clients != 1 || s.Size != 10<<20 {
		t.Errorf("defaults differ from sumi sim: %+v", s)
	}
	for _, bad := range []string{"bogus=1", "mbit=fast", "latency=3"} {
		q, _ := url.ParseQuery(bad)
		if _, err := Spec(Args(q)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if _, err := Spec([]string{"--", "x"}); err == nil {
		t.Errorf("stray argument accepted")
	}
}

func TestURLPath(t *testing.T) {
	for name, want := range map[string]string{
		"index.html": "/", "site/index.html": "/site/", "site/notindex.html": "/site/notindex.html", "myindex.html": "/myindex.html",
		"README.md": "/README.md?render", "docs/a b.markdown": "/docs/a%20b.markdown?render", ".sumi/md.css": "/.sumi/md.css",
		"lib/x?.js": "/lib/x%3F.js",
	} {
		if got := URLPath(name); got != want {
			t.Errorf("URLPath(%q) = %q, want %q", name, got, want)
		}
	}
}
