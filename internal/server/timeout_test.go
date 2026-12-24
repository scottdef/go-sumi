//go:build goexperiment.synctest

package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"sumi/internal/netsim"
)

// serve runs New(ok) on an in-memory listener with a zero-cost link, so
// every elapsed time in these tests is the server's own timer, exactly.
func serve(t *testing.T, f func(dial func() net.Conn)) {
	synctest.Run(func() {
		ln := (&netsim.Link{}).Listen()
		srv := New(http.HandlerFunc(ok))
		srv.ErrorLog = nil
		go srv.Serve(ln)
		defer srv.Close() // also on t.Fatal, or the bubble deadlocks
		f(func() net.Conn {
			c, err := ln.Dial(context.Background(), "", "")
			if err != nil {
				t.Fatal(err)
			}
			return c
		})
	})
}

// waitClosed blocks until the server hangs up and returns how long it took.
// The server may say goodbye first only if it starts with allow.
func waitClosed(t *testing.T, c net.Conn, allow string) time.Duration {
	t.Helper()
	t0 := time.Now()
	b, err := io.ReadAll(c)
	if err != nil || (len(b) > 0 && (allow == "" || !strings.HasPrefix(string(b), allow))) {
		t.Fatalf("at %v read %q, err %v; want a close", time.Since(t0), b, err)
	}
	c.Close()
	return time.Since(t0)
}

func TestReadHeaderTimeoutExact(t *testing.T) {
	serve(t, func(dial func() net.Conn) {
		c := dial()
		io.WriteString(c, "GET / HT") // half a request line, then silence
		// net/http answers a partial line with a 400 before hanging up.
		if d := waitClosed(t, c, "HTTP/1.1 400 "); d != ReadHeaderTimeout {
			t.Fatalf("slow client cut off after %v, want exactly %v", d, ReadHeaderTimeout)
		}
	})
}

func TestIdleTimeoutExact(t *testing.T) {
	serve(t, func(dial func() net.Conn) {
		c := dial()
		if got := rawGet(t, c, 1); got != 200 {
			t.Fatalf("status %d", got)
		}
		if d := waitClosed(t, c, ""); d != IdleTimeout {
			t.Fatalf("idle keep-alive closed after %v, want exactly %v", d, IdleTimeout)
		}
	})
}

func TestHeaderTooLargeInBubble(t *testing.T) {
	serve(t, func(dial func() net.Conn) {
		c := dial()
		defer c.Close()
		if got := rawGet(t, c, MaxHeaderBytes+1); got != http.StatusRequestHeaderFieldsTooLarge {
			t.Fatalf("status %d, want 431", got)
		}
	})
}
