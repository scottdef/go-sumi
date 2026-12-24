// Package guard admits only this browser tab talking to this process.
package guard

import (
	"crypto/subtle"
	"net/http"
)

// Wrap puts h behind three checks. Host must be the literal address sumi
// bound, which defeats DNS rebinding. The session cookie must match. Every
// method other than GET and HEAD must carry "X-Sumi: 1": no other origin can
// send that header without a CORS preflight, and sumi never answers one.
func Wrap(h http.Handler, addr, cookie, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookie)
		switch {
		case r.Host != addr,
			err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(token)) != 1,
			r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Sumi") != "1":
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}
