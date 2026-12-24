// Package server builds sumi's hardened http.Server and its loopback listener.
package server

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

const (
	ReadHeaderTimeout = 10 * time.Second // a slow or half-sent request line is cut off here
	IdleTimeout       = 60 * time.Second // keep-alive connections with nothing to say
	MaxHeaderBytes    = 8 << 10          // request line plus headers, effective
)

// headerSlop is what net/http adds to MaxHeaderBytes before it answers 431
// (Server.initialReadLimitSize, "bufio slop", in Go 1.24).
const headerSlop = 4096

// New wraps h in a server with sumi's limits. ReadTimeout and WriteTimeout
// stay 0: a save may stream slowly, and SSE responses never end.
func New(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: ReadHeaderTimeout,
		IdleTimeout:       IdleTimeout,
		MaxHeaderBytes:    MaxHeaderBytes - headerSlop,
		ErrorLog:          log.New(os.Stderr, "sumi: http: ", 0),
	}
}

// Listen binds a free port on loopback, and returns the literal address
// ("127.0.0.1:P") that guard.Wrap must see in every Host header.
func Listen() (net.Listener, string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", fmt.Errorf("server: listen: %w", err)
	}
	return ln, ln.Addr().String(), nil
}
