//go:build goexperiment.synctest

package sim

import (
	"testing"
	"time"
)

func TestTransferHTTP(t *testing.T) {
	r, err := Transfer(Spec{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: 1 << 20, Clients: 1, Size: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	// request travels one way, response one way, plus 10 MiB of serialization
	want := time.Duration(10<<20*8*1e9/10e6) + 2*50*time.Millisecond
	if r.Virtual < want || r.Virtual > want+want/50 {
		t.Fatalf("virtual %v, model %v", r.Virtual, want)
	}
	if r.Bytes < 10<<20 {
		t.Fatalf("delivered %d", r.Bytes)
	}
	t.Logf("net/http GET 10 MiB @ 10 Mbit/s, 50 ms: virtual %v (model %v), real %v, cpu %v, alloc %d KiB",
		r.Virtual, want, r.Real, r.CPU, r.Alloc>>10)
}
