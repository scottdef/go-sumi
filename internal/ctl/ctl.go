// Package ctl runs sumi's tag-line commands: Acme-style words sent as text
// lines to POST /ctl by the UI's tag line and by `sumi ctl`.
package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"sumi/internal/api"
	"sumi/internal/budget"
	"sumi/internal/hub"
)

// MaxBody bounds one request's command lines.
const MaxBody = 64 << 10

// Context is where a command was issued: the UI sends its open file, which
// is the default argument of Get, Put, Preview, Del and Rename and whose
// directory is where shell commands run. From `sumi ctl` it is empty.
type Context struct{ File string }

// Env is what commands act on.
type Env struct {
	API     *api.API
	Exec    bool                                 // other words run as shell commands
	UI      func(hub.Event)                      // ask open pages to act
	Exit    func()                               // stop sumi
	Sim     func(args []string, w io.Writer) int // `sumi sim` itself, so results match
	Preview string                               // the preview origin, for Preview's answer
}

type command struct {
	usage string
	run   func(s *Server, c Context, args []string, w io.Writer) error
}

// Server runs commands one at a time, in the order they arrive.
type Server struct {
	env  Env
	turn chan struct{} // a one-slot semaphore: blocked senders queue FIFO
	cmds map[string]command
}

func New(env Env) *Server {
	s := &Server{env: env, turn: make(chan struct{}, 1)}
	s.cmds = map[string]command{
		"Get":     {"Get [file]: open file in the editor, or reload the open one", get},
		"Put":     {"Put: save the open file", put},
		"Preview": {"Preview [file]: show file in the preview pane", preview},
		"Del":     {"Del [path]: move path (or the open file) to .sumi-trash", del},
		"New":     {"New path: create an empty file, or a directory if path ends in /", create},
		"Look":    {"Look text: list the paths that contain text (case ignored)", look},
		"Rename":  {"Rename [from] to: move a file or directory", rename},
		"Mem":     {"Mem: memory and runtime figures", mem},
		"Exit":    {"Exit: stop sumi", exit},
		"Sim":     {"Sim [sim flags]: estimate a transfer on the fake clock (as sumi sim)", simulate},
		"Tunnel":  {"Tunnel: open the Network pane (sim estimates, shaped tunnels)", tunnel},
		"Help":    {"Help: this list", help},
	}
	return s
}

// aliases let `sumi ctl open x` read naturally; words are matched case-blind.
// None may shadow a common shell command, since -exec runs those (ls, rm
// and mv would otherwise turn into Look, Del and Rename).
var aliases = map[string]string{"open": "Get", "save": "Put"}

func (s *Server) lookup(word string) (command, bool) {
	if a, ok := aliases[strings.ToLower(word)]; ok {
		word = a
	}
	for name, c := range s.cmds {
		if strings.EqualFold(name, word) {
			return c, true
		}
	}
	return command{}, false
}

// Fields splits a command line on spaces; an argument may be Go-quoted
// (as /api/ls quotes names), so paths with spaces survive.
func Fields(line string) ([]string, error) {
	var out []string
	for line = strings.TrimLeftFunc(line, unicode.IsSpace); line != ""; line = strings.TrimLeftFunc(line, unicode.IsSpace) {
		if line[0] == '"' || line[0] == '`' {
			q, err := strconv.QuotedPrefix(line)
			if err != nil {
				return nil, fmt.Errorf("ctl: bad quoting in %q", line)
			}
			u, _ := strconv.Unquote(q)
			out = append(out, u)
			line = line[len(q):]
			continue
		}
		i := strings.IndexFunc(line, unicode.IsSpace)
		if i < 0 {
			i = len(line)
		}
		out = append(out, line[:i])
		line = line[i:]
	}
	return out, nil
}

// Line joins words into a command line that Fields splits back.
func Line(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = hub.Quote(w)
		if w == "" {
			q[i] = `""`
		}
	}
	return strings.Join(q, " ")
}

// Run executes one command line. Built-ins hold the turn while they run;
// a shell command holds it only to start, so a long build doesn't block Put.
func (s *Server) Run(ctx context.Context, c Context, line string, w io.Writer) error {
	return plain(s.run(ctx, c, line, w))
}

// plain words a file error as "<path>: <reason>", without os.Root's
// internal operation names ("statat").
func plain(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: %w", pe.Path, pe.Err)
	}
	return err
}

func (s *Server) run(ctx context.Context, c Context, line string, w io.Writer) error {
	words, err := Fields(line)
	if err != nil || len(words) == 0 {
		return err
	}
	s.turn <- struct{}{}
	held := true
	defer func() {
		if held {
			<-s.turn
		}
	}()
	if cmd, ok := s.lookup(words[0]); ok {
		return cmd.run(s, c, words[1:], w)
	}
	if !s.env.Exec {
		return fmt.Errorf("unknown command %s (start sumi with -exec to run shell commands)", words[0])
	}
	proc, err := s.start(ctx, c, line, w)
	<-s.turn
	held = false
	if err != nil {
		return err
	}
	return proc()
}

// result is one command's outcome in -json form.
type result struct {
	Cmd string `json:"cmd"`
	OK  bool   `json:"ok"`
	Out string `json:"out"`
	Err string `json:"err,omitempty"`
}

// ServeHTTP is POST /ctl: one command per line of the body, run in order,
// stopping at the first failure. Text by default: each command's output,
// and "?<command>: <error>" for the one that failed (status 422).
// "Accept: application/json" gets one result object per command run.
// The UI passes its open file as ?file=.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		http.Error(w, "commands over 64 KiB", http.StatusRequestEntityTooLarge)
		return
	}
	c := Context{File: r.URL.Query().Get("file")}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n"), "\n")
	asJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if asJSON {
		var out []result
		code := http.StatusOK
		for _, l := range lines {
			if strings.TrimSpace(l) == "" {
				continue
			}
			var b strings.Builder
			err := s.Run(r.Context(), c, l, &limited{w: &b, n: MaxOutput})
			res := result{Cmd: l, OK: err == nil, Out: b.String()}
			if err != nil {
				res.Err, code = err.Error(), http.StatusUnprocessableEntity
			}
			out = append(out, res)
			if err != nil {
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(out)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if err := s.Run(r.Context(), c, l, fw); err != nil {
			if !fw.wrote {
				w.WriteHeader(http.StatusUnprocessableEntity)
			}
			words, _ := Fields(l)
			fmt.Fprintf(fw, "?%s: %v\n", words[0], err)
			return
		}
	}
}

// flushWriter streams command output as it is produced.
type flushWriter struct {
	w     io.Writer
	rc    *http.ResponseController
	wrote bool
}

func (f *flushWriter) Write(b []byte) (int, error) {
	f.wrote = true
	n, err := f.w.Write(b)
	f.rc.Flush()
	return n, err
}

// ---- built-ins

func (s *Server) ui(name, data string) {
	if s.env.UI != nil {
		s.env.UI(hub.Event{Name: "ctl", Data: strings.TrimSpace(name + " " + data)})
	}
}

// fileArg is args[0], or the issuing UI's open file.
func fileArg(c Context, args []string, cmd string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if c.File != "" {
		return c.File, nil
	}
	return "", fmt.Errorf("%s needs a path", cmd)
}

func (s *Server) regular(p string) error {
	fi, err := s.env.API.Root.Stat(p)
	switch {
	case err != nil:
		return err
	case fi.IsDir():
		return &fs.PathError{Op: "open", Path: p, Err: errors.New("is a directory")}
	}
	return nil
}

func get(s *Server, c Context, args []string, w io.Writer) error {
	if len(args) == 0 {
		if c.File == "" {
			return errors.New("Get needs a path")
		}
		s.ui("get", "")
		fmt.Fprintf(w, "reload %s\n", c.File)
		return nil
	}
	if err := s.regular(args[0]); err != nil {
		return err
	}
	s.ui("open", args[0])
	fmt.Fprintf(w, "open %s\n", args[0])
	return nil
}

func put(s *Server, c Context, args []string, w io.Writer) error {
	if s.env.API.RO {
		return api.ErrRO
	}
	s.ui("put", "")
	fmt.Fprintln(w, "save requested")
	return nil
}

func preview(s *Server, c Context, args []string, w io.Writer) error {
	p, err := fileArg(c, args, "Preview")
	if err != nil {
		return err
	}
	if err := s.regular(p); err != nil {
		return err
	}
	s.ui("preview", p)
	u := s.env.Preview + "/" + p
	if ext := strings.ToLower(path.Ext(p)); ext == ".md" || ext == ".markdown" {
		u += "?render"
	}
	fmt.Fprintln(w, u)
	return nil
}

func del(s *Server, c Context, args []string, w io.Writer) error {
	p, err := fileArg(c, args, "Del")
	if err != nil {
		return err
	}
	to, err := s.env.API.Trash(p)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s → %s\n", p, to)
	return nil
}

func create(s *Server, c Context, args []string, w io.Writer) error {
	if len(args) != 1 {
		return errors.New("New needs one path")
	}
	p := args[0]
	var err error
	if strings.HasSuffix(p, "/") {
		err = s.env.API.Mkdir(strings.TrimSuffix(p, "/"))
	} else {
		err = s.env.API.Create(p)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "created %s\n", p)
	return nil
}

func rename(s *Server, c Context, args []string, w io.Writer) error {
	var from, to string
	switch {
	case len(args) == 2:
		from, to = args[0], args[1]
	case len(args) == 1 && c.File != "":
		from, to = c.File, args[0]
	default:
		return errors.New("Rename needs from and to")
	}
	if err := s.env.API.Move(from, to); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s → %s\n", from, to)
	return nil
}

// MaxLook bounds Look's answer and MaxVisit the walk behind it.
const (
	MaxLook  = 100
	MaxVisit = 100000
)

func look(s *Server, c Context, args []string, w io.Writer) error {
	if len(args) == 0 {
		return errors.New("Look needs text")
	}
	needle := strings.ToLower(strings.Join(args, " "))
	var hits []string
	visited, more := 0, 0
	var walk func(dir string)
	walk = func(dir string) {
		ents, err := s.env.API.Root.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			if visited++; visited > MaxVisit {
				return
			}
			p := e.Name()
			if dir != "." {
				p = dir + "/" + p
			}
			if e.IsDir() && (e.Name() == ".git" || e.Name() == api.Trash) {
				continue
			}
			if strings.Contains(strings.ToLower(p), needle) {
				if len(hits) < MaxLook {
					hits = append(hits, p)
				} else {
					more++
				}
			}
			if e.IsDir() {
				walk(p)
			}
		}
	}
	walk(".")
	for _, h := range hits {
		fmt.Fprintln(w, hub.Quote(h))
	}
	if more > 0 {
		fmt.Fprintf(w, "… %d more\n", more)
	}
	if visited > MaxVisit {
		fmt.Fprintf(w, "… stopped after %d entries\n", MaxVisit)
	}
	if len(hits) == 0 {
		fmt.Fprintf(w, "no path contains %q\n", needle)
	}
	return nil
}

func kib(n int64) string {
	if n < 0 {
		return "n/a"
	}
	return strconv.FormatInt(n, 10) + " KiB"
}

func mem(s *Server, c Context, args []string, w io.Writer) error {
	fmt.Fprintf(w, "heap %s · private %s · peak %s · goroutines %d · GOMAXPROCS %d\n",
		kib(int64(budget.Heap()>>10)), kib(budget.PrivateKiB()), kib(budget.PeakKiB()),
		runtime.NumGoroutine(), runtime.GOMAXPROCS(0))
	return nil
}

func exit(s *Server, c Context, args []string, w io.Writer) error {
	if s.env.Exit == nil {
		return errors.New("Exit is not available here")
	}
	fmt.Fprintln(w, "exiting")
	s.env.Exit()
	return nil
}

func simulate(s *Server, c Context, args []string, w io.Writer) error {
	if s.env.Sim == nil {
		return errors.New("Sim is not available here")
	}
	s.ui("pane", "network")
	if code := s.env.Sim(args, w); code != 0 {
		return fmt.Errorf("sim exited %d", code)
	}
	return nil
}

func tunnel(s *Server, c Context, args []string, w io.Writer) error {
	s.ui("pane", "network tunnel")
	fmt.Fprintln(w, "opened the Network pane; from a shell: sumi tunnel -listen ADDR -to ADDR [link flags]")
	return nil
}

func help(s *Server, c Context, args []string, w io.Writer) error {
	names := make([]string, 0, len(s.cmds))
	for n := range s.cmds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintln(w, s.cmds[n].usage)
	}
	if s.env.Exec {
		fmt.Fprintln(w, "any other word: a shell command in the open file's directory")
	}
	return nil
}
