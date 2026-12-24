//go:build goexperiment.synctest

package hub

import (
	"testing"
	"testing/synctest"
)

// Three subscribers, one stalled: the stalled one is dropped exactly when
// event 65 finds its 64-event buffer full, and the other two get all 65.
func TestHubSlowSubscriber(t *testing.T) {
	synctest.Run(func() {
		h := New()
		slow := h.Subscribe()
		type res struct{ got []string }
		done := make(chan res, 2)
		for range 2 {
			s := h.Subscribe()
			go func() {
				var r res
				for {
					select {
					case p := <-s.C:
						r.got = append(r.got, p)
					case <-s.Gone:
						done <- r
						return
					}
				}
			}()
		}
		for i := range Buffer + 1 {
			h.Publish(string(rune('A' + i%26)))
			synctest.Wait() // the fast readers drain before the next event
			dropped := false
			select {
			case <-slow.Gone:
				dropped = true
			default:
			}
			if want := i == Buffer; dropped != want {
				t.Fatalf("after event %d: dropped=%v, want %v", i+1, dropped, want)
			}
		}
		if len(slow.C) != Buffer {
			t.Fatalf("slow subscriber holds %d events, want %d", len(slow.C), Buffer)
		}
		if h.Len() != 2 {
			t.Fatalf("%d subscribers left, want 2", h.Len())
		}
		// End the fast readers by dropping them: fill their buffers.
		h.mu.Lock()
		var rest []*Sub
		for s := range h.subs {
			rest = append(rest, s)
		}
		h.mu.Unlock()
		for _, s := range rest {
			h.drop(s)
		}
		for range 2 {
			if r := <-done; len(r.got) != Buffer+1 {
				t.Fatalf("a fast subscriber got %d events, want %d", len(r.got), Buffer+1)
			}
		}
	})
}
