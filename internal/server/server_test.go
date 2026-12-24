package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

func ok(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }

// rawGet sends one request with a header of n bytes and returns the status.
func rawGet(t *testing.T, c net.Conn, n int) int {
	t.Helper()
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: x\r\nX-Pad: %s\r\n\r\n", strings.Repeat("a", n))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

func TestListenLoopbackAndHeaderLimit(t *testing.T) {
	ln, addr, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") || strings.HasSuffix(addr, ":0") {
		t.Fatalf("addr %q", addr)
	}
	srv := New(http.HandlerFunc(ok))
	go srv.Serve(ln)
	defer srv.Close()
	for _, c := range []struct{ pad, want int }{{4 << 10, 200}, {MaxHeaderBytes + 1, 431}} {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := rawGet(t, conn, c.pad); got != c.want {
			t.Errorf("%d-byte header: %d, want %d", c.pad, got, c.want)
		}
		conn.Close()
	}
}

func TestSettings(t *testing.T) {
	s := New(nil)
	if s.ReadTimeout != 0 || s.WriteTimeout != 0 || s.ReadHeaderTimeout != ReadHeaderTimeout ||
		s.IdleTimeout != IdleTimeout || s.ErrorLog == nil {
		t.Fatalf("%+v", s)
	}
}
