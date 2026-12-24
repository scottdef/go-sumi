//go:build goexperiment.synctest

package hub

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// Timing is asserted exactly: on the fake clock nothing is flaky.
func TestCoalesce(t *testing.T) {
	synctest.Run(func() {
		in := make(chan string)
		out := Coalesce(in, 50*time.Millisecond)
		t0 := time.Now()
		in <- "a.md"
		time.Sleep(20 * time.Millisecond)
		in <- "style.css"
		in <- "a.md"
		synctest.Wait() // every goroutine is now parked: Coalesce must not have emitted yet
		select {
		case b := <-out:
			t.Fatalf("emitted early: %v", b)
		default:
		}
		got := <-out
		if el := time.Since(t0); el != 50*time.Millisecond {
			t.Fatalf("batch after %v, want exactly 50ms", el)
		}
		if !slices.Equal(got, []string{"a.md", "style.css"}) {
			t.Fatalf("batch %v", got)
		}
		time.Sleep(time.Hour) // an hour of quiet costs nothing
		in <- "b.md"
		close(in)
		if got := <-out; !slices.Equal(got, []string{"b.md"}) {
			t.Fatalf("second batch %v", got)
		}
		if _, ok := <-out; ok {
			t.Fatal("out not closed")
		}
	})
}
