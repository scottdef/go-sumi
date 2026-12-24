package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"

	"sumi/internal/budget"
	"sumi/internal/guard"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// A 100 MiB save must stream: RssAnon may not grow by 2 MiB. Measured over a
// real loopback connection, with the default cap (413 after 16 MiB of
// streaming) and with the cap raised to let the whole save through.
func TestSaveStreamsRSS(t *testing.T) {
	if budget.PrivateKiB() < 0 {
		t.Skip("RssAnon is read only on Linux")
	}
	if raceEnabled {
		t.Skip("the race detector's shadow memory swamps RssAnon")
	}
	if testing.Short() {
		t.Skip("writes 100 MiB")
	}
	f := setup(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	defer srv.Close()
	host := srv.Listener.Addr().String()
	srv.Config.Handler = guard.Wrap(f.a.Handler(), host, cookie, token)
	const size = 100 << 20

	put := func(name string, chunked bool) int {
		req, _ := http.NewRequest("PUT", srv.URL+"/f/"+name, io.LimitReader(zeros{}, size))
		if !chunked {
			req.ContentLength = size
		}
		req.AddCookie(&http.Cookie{Name: cookie, Value: token})
		req.Header.Set("X-Sumi", "1")
		req.Header.Set("If-None-Match", "*")
		resp, err := srv.Client().Do(req)
		if err != nil {
			return -1 // the server may hang up mid-body after a 413
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	measure := func(what string, fn func()) {
		fn() // warm up: first-use allocations are not growth
		runtime.GC()
		debug.FreeOSMemory()
		before := budget.PrivateKiB()
		fn()
		runtime.GC()
		after := budget.PrivateKiB()
		t.Logf("%s: RssAnon %d → %d KiB", what, before, after)
		if after-before > 2048 {
			t.Errorf("%s: RssAnon grew %d KiB, budget 2048", what, after-before)
		}
	}

	measure("100 MiB, default 16 MiB cap", func() {
		if got := put("capped", true); got != 413 && got != -1 {
			t.Errorf("capped save: %d, want 413", got)
		}
	})
	f.a.MaxBody = 128 << 20
	n := 0
	measure("100 MiB, cap raised", func() {
		n++
		name := "whole" + string(rune('0'+n))
		if got := put(name, false); got != 201 {
			t.Errorf("save: %d", got)
		}
		if fi, err := os.Stat(filepath.Join(f.dir, name)); err != nil || fi.Size() != size {
			t.Errorf("saved %v %v", fi, err)
		}
		os.Remove(filepath.Join(f.dir, name))
	})
}
