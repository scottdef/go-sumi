//go:build goexperiment.synctest

package autosave

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

var errOffline = errors.New("offline")

// log runs p against saves that fail while down() says so, feeding edits
// at the given offsets, and records what happened, when.
func log(t *testing.T, p Policy, at []time.Duration, down func(try int) bool) []string {
	t.Helper()
	var got []string
	synctest.Run(func() {
		start := time.Now()
		edits, stop := make(chan struct{}), make(chan struct{})
		done := make(chan struct{})
		try := 0
		stamp := func(s string) { got = append(got, fmt.Sprintf("%v %s", time.Since(start), s)) }
		go func() {
			p.Run(edits, stop, func() error {
				try++
				if down(try) {
					return errOffline
				}
				return nil
			}, func(e Event) {
				switch e.Kind {
				case Saved:
					stamp(fmt.Sprintf("saved after %d", e.Tries))
				case Retrying:
					stamp(fmt.Sprintf("try %d failed, wait %v", e.Tries, e.Wait))
				case GaveUp:
					stamp(fmt.Sprintf("gave up after %d", e.Tries))
				}
			})
			close(done)
		}()
		for _, d := range at {
			time.Sleep(d - time.Since(start))
			edits <- struct{}{}
		}
		time.Sleep(time.Hour)
		close(stop)
		<-done
	})
	return got
}

func TestDebounce(t *testing.T) {
	got := log(t, Default, []time.Duration{0, time.Second, 1500 * time.Millisecond, 10 * time.Second}, func(int) bool { return false })
	want := []string{"3.5s saved after 1", "12s saved after 1"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestBackoffThenSaved(t *testing.T) {
	got := log(t, Default, []time.Duration{0}, func(try int) bool { return try <= 3 })
	want := []string{"2s try 1 failed, wait 1s", "3s try 2 failed, wait 2s", "5s try 3 failed, wait 4s", "9s saved after 4"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Offline for good: 14 tries, the last at 4m33s, waits capped at 30 s.
func TestGiveUp(t *testing.T) {
	got := log(t, Default, []time.Duration{0}, func(int) bool { return true })
	if len(got) != 14 || got[13] != "4m33s gave up after 14" || got[5] != "33s try 6 failed, wait 30s" || got[12] != "4m3s try 13 failed, wait 30s" {
		t.Fatalf("got %q", got)
	}
}

// Edits while failing leave the retries alone; after giving up, an edit
// starts over from Idle.
func TestEditsWhileFailing(t *testing.T) {
	got := log(t, Policy{Idle: time.Second, First: time.Second, Max: 2 * time.Second, GiveUp: 4 * time.Second},
		[]time.Duration{0, 2500 * time.Millisecond, 20 * time.Second}, func(try int) bool { return try <= 3 })
	// At 4 s the next retry would start 5 s after the first failure: past GiveUp.
	want := []string{"1s try 1 failed, wait 1s", "2s try 2 failed, wait 2s", "4s gave up after 3", "21s saved after 1"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestStop(t *testing.T) {
	synctest.Run(func() {
		edits, stop := make(chan struct{}, 1), make(chan struct{})
		done := make(chan struct{})
		saves := 0
		go func() { Default.Run(edits, stop, func() error { saves++; return nil }, func(Event) {}); close(done) }()
		edits <- struct{}{}
		time.Sleep(time.Second)
		close(stop)
		<-done
		if saves != 0 {
			t.Fatalf("%d saves after stop", saves)
		}
		edits2 := make(chan struct{})
		done2 := make(chan struct{})
		go func() {
			Default.Run(edits2, make(chan struct{}), func() error { return nil }, func(Event) {})
			close(done2)
		}()
		close(edits2)
		<-done2
	})
}
