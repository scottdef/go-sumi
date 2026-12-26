package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// opts are the global flags. They come before the subcommand
// (sumi -mem 16 serve .); the workbench also takes them after its dir.
type opts struct {
	noOpen bool     // print the URL, don't launch a browser
	mem    int64    // soft heap limit, MiB, for budget.Apply
	ro     bool     // every write is a 403
	exec   bool     // ctl may run non-built-in words as shell commands
	dir    string   // workbench directory
	rest   []string // the subcommand's own arguments
}

// subcommands, in the order -h lists them. "" is the workbench.
var subcommands = []struct{ name, args, help string }{
	{"", "[dir]", "workbench on dir (default .) in the host browser"},
	{"serve", "[-addr 127.0.0.1:8080] [-spa] [dir]", "static web server only; read-only"},
	{"tui", "[-autosave] [dir]", "terminal face: tree, editor, Markdown and HTML previews"},
	{"glass", "[-backend auto|wayland|x11|fb|draw|gdi] [file|dir]", "documents in sumi's own renderer, no browser (sumi-glass)"},
	{"ctl", "[-json] [-pid N] <command> [args…] | -", "talk to a running sumi (sumi ctl help lists commands)"},
	{"sim", "[link flags] [-clients N] [-mib M] [-jitter D] [-loss %] [-seed N] [-hop spec]...", "estimate a transfer on the fake clock"},
	{"tunnel", "-listen A -to B [link flags]", "shape and meter real TCP"},
	{"version", "", "print the version and whether synctest is built in"},
}

var errUnknown = errors.New("unknown subcommand")

// isDir is swapped out by tests so parse stays pure.
var isDir = func(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func globalFlags(o *opts) *flag.FlagSet {
	fs := flag.NewFlagSet("sumi", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // run prints usage itself, once
	fs.BoolVar(&o.noOpen, "no-open", false, "print the URL but don't launch a browser")
	fs.Int64Var(&o.mem, "mem", 20, "soft heap limit in `MiB`")
	fs.BoolVar(&o.ro, "ro", false, "read-only: refuse every write")
	fs.BoolVar(&o.exec, "exec", false, "let ctl run other words as shell commands")
	return fs
}

// parse splits args (without argv[0]) into a subcommand, the global
// options and the subcommand's own arguments. It returns flag.ErrHelp for
// -h, and errUnknown for a bare word that is neither a subcommand nor a
// directory.
func parse(args []string) (string, opts, error) {
	var o opts
	fs := globalFlags(&o)
	if err := fs.Parse(args); err != nil {
		return "", o, err
	}
	if o.mem < 1 {
		return "", o, fmt.Errorf("-mem must be at least 1 MiB, got %d", o.mem)
	}
	pos := fs.Args()
	if len(pos) == 0 {
		o.dir = "."
		return "workbench", o, nil
	}
	switch pos[0] {
	case "help":
		return "", o, flag.ErrHelp
	case "serve", "tui", "glass", "ctl", "sim", "tunnel", "version":
		o.rest = pos[1:]
		return pos[0], o, nil
	}
	// Anything else is the workbench dir, unless it is a bare word that
	// names no directory: then it is far more likely a mistyped subcommand.
	if !isDir(pos[0]) && !strings.ContainsAny(pos[0], `/\.`) {
		return "", o, fmt.Errorf("%w %q", errUnknown, pos[0])
	}
	o.dir = pos[0]
	if err := fs.Parse(pos[1:]); err != nil { // flags after the dir
		return "", o, err
	}
	if len(fs.Args()) > 0 {
		return "", o, fmt.Errorf("unexpected argument %q after %s", fs.Args()[0], o.dir)
	}
	return "workbench", o, nil
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: sumi [global flags] [subcommand] [args…]")
	fmt.Fprintln(w, "\nsubcommands:")
	for _, s := range subcommands {
		fmt.Fprintf(w, "  sumi %-8s %-36s %s\n", s.name, s.args, s.help)
	}
	fmt.Fprintln(w, "\nglobal flags:")
	fs := globalFlags(&opts{})
	fs.SetOutput(w)
	fs.PrintDefaults()
	fmt.Fprintln(w, "\nlink flags: -mbit -latency -window (see sumi sim -h)")
}
