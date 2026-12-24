package netsim

import (
	"io"
	"net"
	"testing"
	"time"
)

// No bubble: the same Link shapes a real TCP tunnel on the wall clock.
func TestRealTunnel(t *testing.T) {
	sink, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan int64)
	go func() {
		c, err := sink.Accept()
		if err != nil {
			return
		}
		n, _ := io.Copy(io.Discard, c)
		c.Close()
		got <- n
	}()
	front, _ := net.Listen("tcp", "127.0.0.1:0")
	l := &Link{Latency: 10 * time.Millisecond, BitsPerSec: 4e6}
	go func() {
		c, err := front.Accept()
		if err != nil {
			return
		}
		u, err := net.Dial("tcp", sink.Addr().String())
		if err != nil {
			c.Close()
			return
		}
		l.Splice(c, u)
	}()
	const n = 256 << 10
	t0 := time.Now()
	c, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	io.CopyN(c, zero{}, n)
	c.Close()
	if m := <-got; m != n {
		t.Fatalf("sink got %d bytes", m)
	}
	el := time.Since(t0)
	want := time.Duration(n*8*1e9/4e6) + l.Latency
	if el < want*9/10 || el > want*3/2 {
		t.Fatalf("real tunnel took %v, model %v", el, want)
	}
	t.Logf("256 KiB through a real 4 Mbit/s tunnel: %v (model %v), metered %d bytes", el, want, l.Up.Bytes())
}
