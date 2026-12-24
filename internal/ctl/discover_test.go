package ctl

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDiscovery(t *testing.T) {
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	os.Chmod(run, 0o755)
	remove, err := Publish(Info{Addr: "127.0.0.1:4242", Cookie: "sumi_4242", Token: "T0KEN", Dir: "/w/proj", PID: 4242})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(run, "sumi", "4242")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "plan9" {
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("discovery file mode %v, want 0600", fi.Mode().Perm())
		}
		if di, _ := os.Stat(filepath.Dir(p)); di.Mode().Perm() != 0o700 {
			t.Errorf("run dir mode %v, want 0700", di.Mode().Perm())
		}
	}
	Publish(Info{Addr: "127.0.0.1:5000", Cookie: "sumi_5000", Token: "T", Dir: "/w/proj/sub", PID: 5000})
	os.WriteFile(filepath.Join(run, "sumi", "77"), []byte("garbage\n"), 0o600) // ignored
	all, err := Running()
	if err != nil || len(all) != 2 {
		t.Fatalf("Running: %v %v", all, err)
	}
	for cwd, want := range map[string]int{"/w/proj/sub/x": 5000, "/w/proj/other": 4242, "/elsewhere": all[0].PID} {
		if got, _ := Pick(all, 0, cwd); got.PID != want {
			t.Errorf("Pick for %s: pid %d, want %d", cwd, got.PID, want)
		}
	}
	if got, err := Pick(all, 4242, "/elsewhere"); err != nil || got.Token != "T0KEN" || got.Dir != "/w/proj" {
		t.Errorf("Pick by pid: %+v %v", got, err)
	}
	if _, err := Pick(all, 1, "/"); err == nil {
		t.Error("Pick of a missing pid succeeded")
	}
	remove()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("discovery file not removed")
	}
}
