//go:build goexperiment.synctest

package watch

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"sumi/internal/root"
)

// A change made 300 ms into a period is reported exactly at the next 1 s
// tick, and nothing is reported while the tree is quiet.
func TestPollTick(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("one"), 0o644)
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)
	r, err := root.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	synctest.Run(func() {
		p := NewPoll(r, time.Second, io.Discard)
		t0 := time.Now()
		time.Sleep(300 * time.Millisecond)
		os.WriteFile(filepath.Join(dir, "a.md"), []byte("three"), 0o644)
		os.WriteFile(filepath.Join(dir, "b.css"), nil, 0o644)
		os.WriteFile(filepath.Join(dir, ".git", "index"), nil, 0o644) // ignored
		var got []string
		got = append(got, <-p.Events())
		if el := time.Since(t0); el != time.Second {
			t.Errorf("first event after %v, want exactly 1s", el)
		}
		got = append(got, <-p.Events())
		if !slices.Equal(got, []string{"a.md", "b.css"}) {
			t.Errorf("events %v", got)
		}
		synctest.Wait()
		if len(p.Events()) != 0 {
			t.Errorf("extra event %q", <-p.Events())
		}

		time.Sleep(time.Hour) // an hour of quiet: no events
		synctest.Wait()
		if len(p.Events()) != 0 {
			t.Errorf("quiet tree produced %q", <-p.Events())
		}
		os.Remove(filepath.Join(dir, "b.css"))
		t1 := time.Now()
		if e := <-p.Events(); e != "b.css" {
			t.Errorf("removal reported as %q", e)
		}
		if el := time.Since(t1); el != time.Second {
			t.Errorf("removal seen after %v, want exactly 1s (the next tick)", el)
		}
		p.Close()
		if _, ok := <-p.Events(); ok {
			t.Error("Events not closed")
		}
	})
}
