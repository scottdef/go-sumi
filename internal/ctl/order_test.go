//go:build goexperiment.synctest

package ctl

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Commands run one at a time in arrival order: three clients that each run
// a 1 s command finish at exactly 1 s, 2 s and 3 s, in the order they came.
func TestCommandOrder(t *testing.T) {
	synctest.Run(func() {
		f := setup(t, false, false) // inside: the Server's turn channel must belong to the bubble
		var order []string
		f.s.cmds["Wait"] = command{"Wait: test", func(s *Server, c Context, args []string, w io.Writer) error {
			order = append(order, args[0])
			time.Sleep(time.Second)
			return nil
		}}
		t0 := time.Now()
		done := make(chan [2]string, 3)
		for _, who := range []string{"a", "b", "c"} {
			go func() {
				f.s.Run(context.Background(), Context{}, "Wait "+who, io.Discard)
				done <- [2]string{who, time.Since(t0).String()}
			}()
			synctest.Wait() // a is running or b is queued before the next client arrives
		}
		var got []string
		for range 3 {
			d := <-done
			got = append(got, d[0]+"@"+d[1])
		}
		if want := []string{"a@1s", "b@2s", "c@3s"}; !slices.Equal(got, want) {
			t.Fatalf("finished %v, want %v", got, want)
		}
		if !slices.Equal(order, []string{"a", "b", "c"}) {
			t.Fatalf("ran in order %v", order)
		}
		// A built-in arriving behind a queue waits its turn too.
		go f.s.Run(context.Background(), Context{}, "Wait d", io.Discard)
		synctest.Wait()
		t1 := time.Now()
		var b strings.Builder
		f.s.Run(context.Background(), Context{}, "Look readme", &b)
		if el := time.Since(t1); el != time.Second || b.String() != "docs/Readme.md\n" {
			t.Fatalf("Look behind a 1 s command: after %v, %q", el, b.String())
		}
	})
}
