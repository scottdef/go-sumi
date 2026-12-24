// Package hub fans file-change events out to the UI.
package hub

import (
	"slices"
	"time"
)

// Coalesce batches events arriving within d of the first event of a batch,
// so a save that touches five files reloads the preview once.
func Coalesce(in <-chan string, d time.Duration) <-chan []string {
	out := make(chan []string)
	go func() {
		defer close(out)
		for {
			first, ok := <-in
			if !ok {
				return
			}
			batch := []string{first}
			t := time.NewTimer(d)
			for open := true; open; {
				select {
				case ev, ok := <-in:
					if !ok {
						t.Stop()
						out <- batch
						return
					}
					if !slices.Contains(batch, ev) {
						batch = append(batch, ev)
					}
				case <-t.C:
					open = false
				}
			}
			out <- batch
		}
	}()
	return out
}
