//go:build goexperiment.synctest

package sim

import (
	"errors"
	"strings"
	"testing"
	"time"

	"sumi/internal/autosave"
)

// T4.5's use: how long does autosave's offline retry take to give up?
func TestCostAutosaveOffline(t *testing.T) {
	offline := errors.New("offline")
	var last autosave.Event
	c, err := Cost(func() {
		edits, stop := make(chan struct{}, 1), make(chan struct{})
		edits <- struct{}{} // one edit, then the disk is gone for good
		autosave.Default.Run(edits, stop, func() error { return offline }, func(e autosave.Event) {
			if last = e; e.Kind == autosave.GaveUp {
				close(stop)
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Virtual != 4*time.Minute+33*time.Second || last.Kind != autosave.GaveUp || last.Tries != 14 || last.Err != offline {
		t.Fatalf("virtual %v, last %+v", c.Virtual, last)
	}
	if c.Real > time.Second || c.Alloc > 1<<20 {
		t.Errorf("dry run cost real %v, alloc %d", c.Real, c.Alloc)
	}
	var b strings.Builder
	c.Write(&b)
	if !strings.HasPrefix(b.String(), "virtual   4m33s · real ") {
		t.Errorf("line %q", b.String())
	}
	t.Logf("autosave gives up offline: %s", strings.TrimSpace(b.String()))
}

func TestCostErrors(t *testing.T) {
	if _, err := Cost(func() { panic("boom") }); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("panic: %v", err)
	}
	if _, err := Cost(func() { <-make(chan int) }); err == nil {
		t.Error("deadlock: no error")
	}
	c, err := Cost(func() { time.Sleep(90 * time.Minute) })
	if err != nil || c.Virtual != 90*time.Minute {
		t.Errorf("sleep: %v %v", c.Virtual, err)
	}
}
