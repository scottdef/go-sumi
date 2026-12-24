package guard

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWrap(t *testing.T) {
	const addr, name, tok = "127.0.0.1:4242", "sumi_4242", "s3cret"
	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), addr, name, tok)
	cases := []struct {
		method, host, cookie, xsumi string
		want                        int
	}{
		{"GET", addr, tok, "", 200},
		{"GET", "evil.example:4242", tok, "", 403}, // DNS rebinding
		{"GET", addr, "", "", 403},                 // no session
		{"GET", addr, "wrong", "", 403},
		{"PUT", addr, tok, "", 403},     // cross-site form or fetch without the header
		{"OPTIONS", addr, tok, "", 403}, // preflight is never answered
		{"PUT", addr, tok, "1", 200},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "http://"+c.host+"/f/a.md", nil)
		r.Host = c.host
		if c.cookie != "" {
			r.AddCookie(&http.Cookie{Name: name, Value: c.cookie})
		}
		if c.xsumi != "" {
			r.Header.Set("X-Sumi", c.xsumi)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s host=%s cookie=%q x-sumi=%q: got %d, want %d", c.method, c.host, c.cookie, c.xsumi, w.Code, c.want)
		}
	}
}
