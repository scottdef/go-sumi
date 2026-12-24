//go:build goexperiment.synctest

// Package bubble runs code on a synctest bubble's fake clock. It exists only
// in binaries built with GOEXPERIMENT=synctest (Go 1.24; the experiment and
// synctest.Run are gone from Go 1.26 on).
package bubble

import (
	"fmt"
	"testing/synctest"
)

// Available reports whether this binary was built with the experiment.
const Available = true

// Run executes f in a bubble. The clock starts at 2000-01-01 00:00 UTC and
// jumps forward whenever every goroutine in the bubble is durably blocked
// (channel operations, select, sync.Cond.Wait, time.Sleep). Run returns
// once every goroutine f started has exited. A deadlock comes back as an
// error instead of killing the process. A panic in any other goroutine of
// the bubble still crashes, so simulated goroutines must recover their own.
func Run(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("bubble: %v", r)
		}
	}()
	synctest.Run(f)
	return nil
}

// Wait blocks until every other goroutine in the bubble is durably blocked.
func Wait() { synctest.Wait() }
