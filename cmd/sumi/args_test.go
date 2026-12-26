package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	dirs := map[string]bool{"site": true, "docs": true}
	defer func(f func(string) bool) { isDir = f }(isDir)
	isDir = func(p string) bool { return dirs[p] }

	cases := []struct {
		args    []string
		cmd     string
		want    opts
		wantErr error // nil, flag.ErrHelp, errUnknown, or errAny
	}{
		{nil, "workbench", opts{dir: ".", mem: 20}, nil},
		{[]string{"site"}, "workbench", opts{dir: "site", mem: 20}, nil},
		{[]string{"docs"}, "workbench", opts{dir: "docs", mem: 20}, nil}, // a dir that looks like a word
		{[]string{"./new"}, "workbench", opts{dir: "./new", mem: 20}, nil},
		{[]string{"-no-open", "-mem", "16", "-ro", "-exec", "site"}, "workbench",
			opts{noOpen: true, mem: 16, ro: true, exec: true, dir: "site"}, nil},
		{[]string{"site", "-no-open"}, "workbench", opts{noOpen: true, mem: 20, dir: "site"}, nil},
		{[]string{"serve", "-addr", ":8080", "."}, "serve", opts{mem: 20, rest: []string{"-addr", ":8080", "."}}, nil},
		{[]string{"-ro", "serve"}, "serve", opts{ro: true, mem: 20, rest: []string{}}, nil},
		{[]string{"tui"}, "tui", opts{mem: 20, rest: []string{}}, nil},
		{[]string{"ctl", "look", "x"}, "ctl", opts{mem: 20, rest: []string{"look", "x"}}, nil},
		{[]string{"sim", "-mbit", "5"}, "sim", opts{mem: 20, rest: []string{"-mbit", "5"}}, nil},
		{[]string{"tunnel", "-to", "a:1"}, "tunnel", opts{mem: 20, rest: []string{"-to", "a:1"}}, nil},
		{[]string{"version"}, "version", opts{mem: 20, rest: []string{}}, nil},
		{[]string{"-h"}, "", opts{}, flag.ErrHelp},
		{[]string{"help"}, "", opts{}, flag.ErrHelp},
		{[]string{"srve"}, "", opts{}, errUnknown},
		{[]string{"-bogus"}, "", opts{}, errAny},
		{[]string{"-mem", "0"}, "", opts{}, errAny},
		{[]string{"site", "extra"}, "", opts{}, errAny},
	}
	for _, c := range cases {
		cmd, o, err := parse(c.args)
		switch {
		case c.wantErr == errAny && err != nil, c.wantErr != nil && errors.Is(err, c.wantErr):
			continue
		case c.wantErr != nil || err != nil:
			t.Errorf("parse(%q): err %v, want %v", c.args, err, c.wantErr)
			continue
		}
		if cmd != c.cmd || o.noOpen != c.want.noOpen || o.mem != c.want.mem || o.ro != c.want.ro ||
			o.exec != c.want.exec || o.dir != c.want.dir || !slices.Equal(o.rest, c.want.rest) {
			t.Errorf("parse(%q) = %q %+v, want %q %+v", c.args, cmd, o, c.cmd, c.want)
		}
	}
}

var errAny = errors.New("any error")

func TestRunExitCodes(t *testing.T) {
	cases := []struct {
		args []string
		code int
		out  string // substring of stdout+stderr
	}{
		{[]string{"-h"}, 0, "sumi serve"},
		{[]string{"help"}, 0, "sumi tunnel"},
		{[]string{"frobnicate"}, 2, `unknown subcommand "frobnicate"`},
		{[]string{"-bogus"}, 2, "usage:"},
		{[]string{"tui"}, 1, "needs a terminal"},
		{[]string{"tui", "a", "b"}, 2, "one directory at most"},
		{[]string{"ctl"}, 2, "no command"},
		{[]string{"version"}, 0, "synctest="},
		{[]string{"sim", "-h"}, 0, "-clients"},
		{[]string{"sim", "-nope"}, 2, ""},
		{[]string{"tunnel"}, 2, "-to is required"},
		{[]string{"serve", "-h"}, 0, "-spa"},
		{[]string{"serve", "a", "b"}, 2, "one directory at most"},
	}
	for _, c := range cases {
		var out bytes.Buffer
		if code := run(c.args, &out, &out); code != c.code || !strings.Contains(out.String(), c.out) {
			t.Errorf("run(%q) = %d, output %q; want %d containing %q", c.args, code, out.String(), c.code, c.out)
		}
	}
}

// A subcommand's -h prints its flags once, on stdout; a bad flag prints the
// error and the flags on stderr only.
func TestSubcommandHelp(t *testing.T) {
	for _, sub := range []string{"serve", "tui", "sim", "tunnel", "ctl"} {
		var out, errw bytes.Buffer
		if code := run([]string{sub, "-h"}, &out, &errw); code != 0 || errw.Len() != 0 ||
			!strings.HasPrefix(out.String(), "usage of sumi "+sub+":\n") ||
			duplicated(out.String()) {
			t.Errorf("sumi %s -h: %d, stdout %q, stderr %q", sub, code, out.String(), errw.String())
		}
		out.Reset()
		errw.Reset()
		if code := run([]string{sub, "-nope"}, &out, &errw); code != 2 || out.Len() != 0 ||
			!strings.Contains(errw.String(), "flag provided but not defined: -nope") || duplicated(errw.String()) {
			t.Errorf("sumi %s -nope: %d, stdout %q, stderr %q", sub, code, out.String(), errw.String())
		}
	}
}

// duplicated reports a flag line that appears twice.
func duplicated(s string) bool {
	seen := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "  -") {
			if seen[l] {
				return true
			}
			seen[l] = true
		}
	}
	return false
}

func TestUsageListsEverySubcommand(t *testing.T) {
	var b bytes.Buffer
	usage(&b)
	for _, s := range subcommands {
		if !strings.Contains(b.String(), "sumi "+s.name) {
			t.Errorf("usage lacks %q", s.name)
		}
	}
}

// docs/MANUAL.md documents every subcommand and every flag -h prints, so the
// manual can't fall behind the code unnoticed (T6.4).
func TestManualCoversFlags(t *testing.T) {
	b, err := os.ReadFile("../../docs/MANUAL.md")
	if err != nil {
		t.Fatal(err)
	}
	manual := string(b)
	flagRE := regexp.MustCompile(`(?m)^  (-[a-z-]+)`)
	check := func(where string, args ...string) {
		var out bytes.Buffer
		run(args, &out, &out)
		for _, m := range flagRE.FindAllStringSubmatch(out.String(), -1) {
			if !strings.Contains(manual, "`"+m[1]+"`") && !strings.Contains(manual, "`"+m[1]+" ") {
				t.Errorf("MANUAL.md lacks %s's %s", where, m[1])
			}
		}
	}
	check("sumi", "-h")
	for _, s := range subcommands {
		if s.name != "" && !strings.Contains(manual, "`sumi "+s.name) {
			t.Errorf("MANUAL.md lacks sumi %s", s.name)
		}
		if s.name != "" && s.name != "version" && (s.name != "glass" || glassBuilt) {
			check("sumi "+s.name, s.name, "-h")
		}
	}
}
