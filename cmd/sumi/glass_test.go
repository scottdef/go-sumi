//go:build glass

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlassCommand(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# A\n\n[b](b.md)\n"), 0o644)
	for _, c := range []struct {
		args []string
		code int
		out  string
	}{
		{[]string{"glass", "-licenses"}, 0, "Redistribution and use in source and binary forms"},
		{[]string{"glass", "-size", "10x10", dir}, 2, "-size wants WxH"},
		{[]string{"glass", "-size", "big", dir}, 2, "-size wants WxH"},
		{[]string{"glass", "-backend", "gdi", dir}, 2, `unknown backend "gdi"`},
		{[]string{"glass", dir, dir}, 2, "one file or directory at most"},
		{[]string{"glass", "-backend", "headless", filepath.Join(dir, "missing.md")}, 1, "no such file"},
		{[]string{"version"}, 0, "glass=true"},
	} {
		var out bytes.Buffer
		if code := run(c.args, &out, &out); code != c.code || !strings.Contains(out.String(), c.out) {
			t.Errorf("run(%q) = %d, %q; want %d containing %q", c.args, code, out.String(), c.code, c.out)
		}
	}
}

// TestGlassHeadless runs the whole viewer on the headless screen: keys
// come from stdin, so q quits it.
func TestGlassHeadless(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# A\n\n[b](b.md)\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.md"), []byte("# B\n"), 0o644)
	for _, keys := range []string{"q", "\t\r\x7fq", ""} { // quit; follow, back, quit; end of input
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		stdin := os.Stdin
		os.Stdin = r
		w.WriteString(keys)
		w.Close()
		var out bytes.Buffer
		code := run([]string{"glass", "-backend", "headless", "-size", "320x200", filepath.Join(dir, "a.md")}, &out, &out)
		os.Stdin = stdin
		r.Close()
		if code != 0 {
			t.Errorf("keys %q: exit %d, %s", keys, code, out.String())
		}
	}
}
