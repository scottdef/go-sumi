//go:build goexperiment.synctest

package sim

import (
	"slices"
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

func TestSamples(t *testing.T) {
	spec := Spec{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: 1 << 20, Clients: 1, Size: 10 << 20, Every: time.Second}
	r, err := Transfer(spec)
	if err != nil {
		t.Fatal(err)
	}
	// One sample per whole second of the run, on the 1 s grid.
	if r.Every != time.Second || len(r.Samples) != int(r.Virtual/time.Second) {
		t.Fatalf("every %v, %d samples over %v", r.Every, len(r.Samples), r.Virtual)
	}
	at, mbit := r.Throughput()
	if len(at) != len(r.Samples)+1 || at[len(at)-1] != r.Virtual || at[0] != time.Second {
		t.Fatalf("points at %v", at)
	}
	t.Logf("Mbit/s per second: %.4f", mbit)
	// After the first second (request, slow start of the pipe) the link runs at its rate.
	for i, m := range mbit[1 : len(mbit)-1] {
		if m < 9.9 || m > 10.1 {
			t.Errorf("second %d: %.4f Mbit/s on a 10 Mbit/s link", i+2, m)
		}
	}
	var sum float64
	for i, m := range mbit {
		d := at[i]
		if i > 0 {
			d -= at[i-1]
		}
		sum += m * 1e6 / 8 * d.Seconds()
	}
	if int64(sum+0.5) != r.Bytes {
		t.Errorf("throughput integrates to %.0f bytes, delivered %d", sum, r.Bytes)
	}

	// 1 ms over an 8.49 s run would be 8,488 samples: it halves until under
	// MaxSamples, at 16 ms (8 ms would still be 1,061).
	spec.Every = time.Millisecond
	r, err = Transfer(spec)
	if err != nil {
		t.Fatal(err)
	}
	if r.Every != 16*time.Millisecond || len(r.Samples) != int(r.Virtual/r.Every) {
		t.Fatalf("every %v, %d samples over %v", r.Every, len(r.Samples), r.Virtual)
	}
	fine, _ := Transfer(Spec{Latency: 50 * time.Millisecond, BitsPerSec: 10e6, Window: 1 << 20, Clients: 1, Size: 10 << 20, Every: 16 * time.Millisecond})
	if !slices.Equal(fine.Samples, r.Samples) {
		t.Errorf("halved series differs from sampling at 16 ms directly")
	}
}
