package ctl

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"sumi/internal/api"
	"sumi/internal/hub"
	"sumi/internal/root"
)

type fixture struct {
	dir    string
	s      *Server
	events []hub.Event
	exited bool
}

func setup(t *testing.T, ro, exec bool) *fixture {
	f := &fixture{dir: t.TempDir()}
	os.MkdirAll(filepath.Join(f.dir, "docs", "deep"), 0o755)
	os.WriteFile(filepath.Join(f.dir, "docs", "Readme.md"), []byte("# r\n"), 0o644)
	os.WriteFile(filepath.Join(f.dir, "docs", "deep", "notes.txt"), []byte("n"), 0o644)
	os.WriteFile(filepath.Join(f.dir, "has space.md"), nil, 0o644)
	os.MkdirAll(filepath.Join(f.dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(f.dir, ".git", "readme-in-git"), nil, 0o644)
	r, err := root.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	f.s = New(Env{
		API: &api.API{Root: r, RO: ro}, Exec: exec, Preview: "http://127.0.0.1:9",
		UI:   func(e hub.Event) { f.events = append(f.events, e) },
		Exit: func() { f.exited = true },
		Sim: func(args []string, w io.Writer) int {
			io.WriteString(w, "sim "+strings.Join(args, " ")+"\n")
			return 0
		},
	})
	return f
}

// run executes one line and returns its output and error.
func (f *fixture) run(file, line string) (string, error) {
	var b strings.Builder
	err := f.s.Run(context.Background(), Context{File: file}, line, &b)
	return b.String(), err
}

func TestFields(t *testing.T) {
	for line, want := range map[string][]string{
		"Look foo":                 {"Look", "foo"},
		`  Rename "a b.md"  c.md `: {"Rename", "a b.md", "c.md"},
		`New "tab\tname"`:          {"New", "tab\tname"},
		"":                         nil,
	} {
		got, err := Fields(line)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Fields(%q) = %q, %v", line, got, err)
		}
		if want != nil {
			if back, _ := Fields(Line(want)); !slices.Equal(back, want) {
				t.Errorf("Line round trip of %q gave %q", want, back)
			}
		}
	}
	if _, err := Fields(`Look "unterminated`); err == nil {
		t.Error("bad quoting accepted")
	}
}

func TestCommands(t *testing.T) {
	f := setup(t, false, false)
	cases := []struct {
		file, line, out, err string
		event                string // the ctl event the UI gets, if any
	}{
		{"", "Get docs/Readme.md", "open docs/Readme.md\n", "", "open docs/Readme.md"},
		{"", "open docs/Readme.md", "open docs/Readme.md\n", "", "open docs/Readme.md"}, // alias, any case
		{"", "Get docs", "", "is a directory", ""},
		{"", "Get nope.md", "", "nope.md: no such file", ""},
		{"", "Get ../etc/passwd", "", "invalid argument", ""},
		{"docs/Readme.md", "Get", "reload docs/Readme.md\n", "", "get"},
		{"", "Get", "", "needs a path", ""},
		{"", "Put", "save requested\n", "", "put"},
		{"docs/Readme.md", "Preview", "http://127.0.0.1:9/docs/Readme.md?render\n", "", "preview docs/Readme.md"},
		{"", `Preview "has space.md"`, "http://127.0.0.1:9/has space.md?render\n", "", "preview has space.md"},
		{"", "New fresh.txt", "created fresh.txt\n", "", ""},
		{"", "New fresh.txt", "", "file already exists", ""},
		{"", "New made/sub/", "created made/sub/\n", "", ""},
		{"", "Rename fresh.txt made/sub/moved.txt", "fresh.txt → made/sub/moved.txt\n", "", ""},
		{"made/sub/moved.txt", "Rename again.txt", "made/sub/moved.txt → again.txt\n", "", ""},
		{"", "Rename again.txt docs", "", "file already exists", ""},
		{"", "LOOK readme", "docs/Readme.md\n", "", ""}, // .git is not searched
		{"", "Look deep", "docs/deep\ndocs/deep/notes.txt\n", "", ""},
		{"", "Look space", `"has space.md"` + "\n", "", ""},
		{"", "Look zzz", "no path contains \"zzz\"\n", "", ""},
		{"", "Sim -mbit 10", "sim -mbit 10\n", "", "pane network"},
		{"", "Tunnel", "", "", "pane network tunnel"},
		{"", "make all", "", "unknown command make (start sumi with -exec", ""},
	}
	for _, c := range cases {
		f.events = nil
		out, err := f.run(c.file, c.line)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: err %v, want %q", c.line, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.line, err)
			continue
		}
		if c.out != "" && out != c.out {
			t.Errorf("%q: out %q, want %q", c.line, out, c.out)
		}
		var ev string
		if len(f.events) > 0 {
			ev = f.events[0].Data
			if f.events[0].Name != "ctl" {
				t.Errorf("%q: event name %q", c.line, f.events[0].Name)
			}
		}
		if ev != c.event {
			t.Errorf("%q: event %q, want %q", c.line, ev, c.event)
		}
	}
	out, err := f.run("again.txt", "Del")
	if err != nil || !strings.HasPrefix(out, "again.txt → .sumi-trash/") {
		t.Errorf("Del: %q %v", out, err)
	}
	if out, _ := f.run("", "Mem"); !strings.HasPrefix(out, "heap ") || !strings.Contains(out, "GOMAXPROCS") {
		t.Errorf("Mem: %q", out)
	}
	if out, _ := f.run("", "Help"); !strings.Contains(out, "Look text:") || strings.Contains(out, "shell command") {
		t.Errorf("Help: %q", out)
	}
	if out, err := f.run("", "Exit"); err != nil || out != "exiting\n" || !f.exited {
		t.Errorf("Exit: %q %v %v", out, err, f.exited)
	}
}

func TestReadOnly(t *testing.T) {
	f := setup(t, true, false)
	for _, line := range []string{"New x", "New d/", "Rename docs d2", "Del docs/Readme.md", "Put"} {
		if _, err := f.run("", line); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Errorf("%q under -ro: %v", line, err)
		}
	}
	if _, err := f.run("", "Look readme"); err != nil {
		t.Errorf("Look under -ro: %v", err)
	}
}

func TestExec(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
		t.Skip("sh")
	}
	f := setup(t, false, true)
	out, err := f.run("docs/deep/notes.txt", "pwd; echo err >&2; ls")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Fields(out)[0], "/docs/deep") || !strings.Contains(out, "err\n") || !strings.Contains(out, "notes.txt") {
		t.Errorf("exec in the file's directory: %q", out)
	}
	if out, err := f.run("", "ls"); err != nil || !strings.Contains(out, "docs") || strings.Contains(out, "no path contains") {
		t.Errorf("ls must reach the shell, not Look: %q %v", out, err)
	}
	if _, err := f.run("", "false"); err == nil || !strings.Contains(err.Error(), "exit status 1") {
		t.Errorf("failing command: %v", err)
	}
	if _, err := f.run("", "exit 3"); err != nil || !f.exited { // built-ins win over the shell, case-blind
		t.Errorf("exit with -exec ran the shell: %v", err)
	}
	out, err = f.run("", "yes sumi")
	if err != errOutput || len(out) != MaxOutput {
		t.Errorf("endless output: %d bytes, %v", len(out), err)
	}
	if out, _ := f.run("", "Help"); !strings.Contains(out, "shell command") {
		t.Errorf("Help with -exec: %q", out)
	}
}

func TestHTTP(t *testing.T) {
	f := setup(t, false, false)
	post := func(target, body, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", target, strings.NewReader(body))
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		f.s.ServeHTTP(w, r)
		return w
	}
	w := post("/ctl", "New a.txt\nRename a.txt b.txt\n\nLook b.txt\n", "")
	if w.Code != 200 || w.Body.String() != "created a.txt\na.txt → b.txt\nb.txt\n" {
		t.Fatalf("in order: %d %q", w.Code, w.Body.String())
	}
	w = post("/ctl", "New c.txt\nGet nope\nNew never.txt\n", "")
	if w.Code != 200 || w.Body.String() != "created c.txt\n?Get: nope: no such file or directory\n" {
		t.Fatalf("stops at the failure: %d %q", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(f.dir, "never.txt")); err == nil {
		t.Fatal("ran a command after the failing one")
	}
	if w := post("/ctl", "Get nope\n", ""); w.Code != 422 || !strings.HasPrefix(w.Body.String(), "?Get: ") {
		t.Fatalf("first command fails: %d %q", w.Code, w.Body.String())
	}
	w = post("/ctl?file=docs/Readme.md", "Preview\nGet nope\n", "application/json")
	var res []result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 422 || len(res) != 2 || !res[0].OK || res[1].OK || res[1].Err == "" {
		t.Fatalf("json: %d %s", w.Code, w.Body.String())
	}
	if w := httptest.NewRecorder(); true {
		f.s.ServeHTTP(w, httptest.NewRequest("GET", "/ctl", nil))
		if w.Code != 405 {
			t.Fatalf("GET /ctl: %d", w.Code)
		}
	}
	if w := post("/ctl", strings.Repeat("x", MaxBody+1), ""); w.Code != 413 {
		t.Fatalf("oversized: %d", w.Code)
	}
}
