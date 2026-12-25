// Package autosave saves an editor's buffer after a pause in typing, and
// keeps retrying with backoff while saves fail (a full disk, a read-only
// remount, a network mount that went away), until it gives up.
package autosave

import "time"

// Policy is when to save and how to retry.
type Policy struct {
	Idle   time.Duration // save this long after the last edit
	First  time.Duration // wait before the first retry; it doubles each time
	Max    time.Duration // the longest wait between retries
	GiveUp time.Duration // no retry starts later than this after the first failure
}

// Default saves 2 s after typing stops, and retries after 1, 2, 4, 8, 16,
// then every 30 s. Offline from the start, it gives up after 14 tries,
// 4m33s after the edit (the last retry at 4m31s after the first failure):
// sim.Cost measures it exactly in sim's tests.
var Default = Policy{Idle: 2 * time.Second, First: time.Second, Max: 30 * time.Second, GiveUp: 5 * time.Minute}

// Kind is what happened.
type Kind int

const (
	Saved    Kind = iota // a save worked, after Tries tries
	Retrying             // try Tries failed with Err; the next comes after Wait
	GaveUp               // try Tries failed with Err, and no more come until the next edit
)

// Event is one outcome, for the editor's status line.
type Event struct {
	Kind  Kind
	Tries int
	Err   error
	Wait  time.Duration
}

// Run applies p until stop or edits is closed. Each receive on edits is an
// edit: the save comes p.Idle after the last one. While saves fail, edits
// don't push the retries back, since a retry saves them too; after giving
// up, the next edit starts over. save and note are called from Run's
// goroutine, one at a time.
func (p Policy) Run(edits, stop <-chan struct{}, save func() error, note func(Event)) {
	t := time.NewTimer(time.Hour)
	t.Stop()
	defer t.Stop()
	var (
		armed, failing bool
		since          time.Time // the first failure
		wait           time.Duration
		tries          int
	)
	for {
		select {
		case <-stop:
			return
		case _, ok := <-edits:
			if !ok {
				return
			}
			if !failing {
				t.Reset(p.Idle) // since Go 1.23 a Reset timer never delivers a stale tick
				armed = true
			}
		case <-t.C:
			if !armed {
				continue
			}
			tries++
			err := save()
			if err == nil {
				note(Event{Kind: Saved, Tries: tries})
				armed, failing, tries = false, false, 0
				continue
			}
			if !failing {
				failing, since, wait = true, time.Now(), p.First
			} else {
				wait = min(2*wait, p.Max)
			}
			if time.Since(since)+wait > p.GiveUp {
				note(Event{Kind: GaveUp, Tries: tries, Err: err})
				armed, failing, tries = false, false, 0
				continue
			}
			note(Event{Kind: Retrying, Tries: tries, Err: err, Wait: wait})
			t.Reset(wait)
		}
	}
}
