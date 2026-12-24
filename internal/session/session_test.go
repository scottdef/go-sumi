package session

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sumi/internal/guard"
)

func TestHandshake(t *testing.T) {
	s := New(4242)
	if len(s.Token) != 26 || s.Cookie != "sumi_4242" || s.Addr != "127.0.0.1:4242" {
		t.Fatalf("%+v", s)
	}
	if New(4242).Token == s.Token {
		t.Fatal("tokens repeat")
	}
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("app")) })
	h := s.Handshake(guard.Wrap(app, s.Addr, s.Cookie, s.Token))

	do := func(method, target, host string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		r.Host = host
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	cases := []struct {
		name, method, target, host string
		want                       int
	}{
		{"good token", "GET", "/?t=" + s.Token, s.Addr, 303},
		{"wrong token", "GET", "/?t=nope", s.Addr, 403},
		{"empty token", "GET", "/?t=", s.Addr, 403},
		{"two tokens", "GET", "/?t=" + s.Token + "&t=" + s.Token, s.Addr, 403},
		{"rebinding host", "GET", "/?t=" + s.Token, "evil.example:4242", 403},
		{"no token, no cookie", "GET", "/", s.Addr, 403}, // falls through to guard
		{"token on another path", "GET", "/api/ls?t=" + s.Token, s.Addr, 403},
		{"POST with token", "POST", "/?t=" + s.Token, s.Addr, 403},
	}
	for _, c := range cases {
		if w := do(c.method, c.target, c.host, nil); w.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, w.Code, c.want)
		}
	}

	w := do("GET", "/?t="+s.Token, s.Addr, nil)
	if loc := w.Header().Get("Location"); loc != "/" || strings.Contains(loc, s.Token) {
		t.Fatalf("Location %q", loc)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers %v", w.Header())
	}
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("cookies %v", cs)
	}
	c := cs[0]
	if c.Name != s.Cookie || c.Value != s.Token || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie %+v", c)
	}
	if w := do("GET", "/", s.Addr, c); w.Code != 200 || w.Body.String() != "app" {
		t.Fatalf("cookie did not pass guard: %d %q", w.Code, w.Body)
	}
	if w := do("GET", "/?t="+s.Token, s.Addr, c); w.Code != 303 { // reload of the launch URL
		t.Fatalf("second handshake: %d", w.Code)
	}
	if !strings.HasPrefix(s.URL(), "http://127.0.0.1:4242/?t=") {
		t.Fatal(s.URL())
	}
}
