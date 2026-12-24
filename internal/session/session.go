// Package session hands the browser tab its cookie: the launch URL carries a
// one-per-run token, which becomes an HttpOnly cookie and leaves the address bar.
package session

import (
	"crypto/rand"
	"crypto/subtle"
	"net/http"
	"strconv"
)

// Session is one run's credential, bound to the UI's loopback port.
type Session struct {
	Addr   string // "127.0.0.1:P", the only Host accepted
	Cookie string // "sumi_P": one cookie per port, so two sumis never collide
	Token  string // 26 base32 characters, 130 bits
}

func New(port int) *Session {
	p := strconv.Itoa(port)
	return &Session{Addr: "127.0.0.1:" + p, Cookie: "sumi_" + p, Token: rand.Text()}
}

// URL is what sumi prints and opens.
func (s *Session) URL() string { return "http://" + s.Addr + "/?t=" + s.Token }

// Handshake answers GET /?t=<token> and passes everything else to next,
// which is expected to be behind guard.Wrap(…, s.Addr, s.Cookie, s.Token).
// The token stays valid for the whole run, so reloading the launch URL works.
func (s *Session) Handshake(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := r.URL.Query()["t"]
		if r.URL.Path != "/" || !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Host != s.Addr || len(t) != 1 || subtle.ConstantTimeCompare([]byte(t[0]), []byte(s.Token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: s.Cookie, Value: s.Token, Path: "/",
			HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer") // the token is in this URL
		h.Set("Location", "/")
		w.WriteHeader(http.StatusSeeOther)
	})
}
