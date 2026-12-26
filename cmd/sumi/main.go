// Command sumi turns a directory into a workbench in the host browser, and
// carries a small network lab. It only parses flags and dispatches.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
	"sumi/internal/ctl"
	"sumi/internal/netsim"
	"sumi/internal/sim"
	"sumi/internal/static"
	"sumi/internal/tui"
	"sumi/internal/workbench"
)

var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run is main without the exit, so tests can check exit codes: 0 ok,
// 1 runtime failure, 2 usage error.
func run(args []string, stdout, stderr io.Writer) int {
	cmd, o, err := parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		usage(stdout)
		return 0
	case err != nil:
		fmt.Fprintln(stderr, "sumi:", err)
		usage(stderr)
		return 2
	}
	budget.Apply(o.mem) // soft heap limit; + code pages stays under the 32 MiB ceiling
	switch cmd {
	case "sim":
		return cmdSim(o.rest, stdout, stderr)
	case "tunnel":
		return cmdTunnel(o.rest, stdout, stderr)
	case "version":
		fmt.Fprintf(stdout, "sumi %s synctest=%v glass=%v\n", version, bubble.Available, glassBuilt)
		return 0
	case "serve":
		return cmdServe(o.rest, stdout, stderr)
	case "tui":
		return cmdTUI(o, stdout, stderr)
	case "glass":
		return cmdGlass(o.rest, stdout, stderr)
	case "ctl":
		return cmdCtl(o.rest, os.Stdin, stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = workbench.Run(ctx, workbench.Config{Dir: o.dir, RO: o.ro, Exec: o.exec, NoOpen: o.noOpen, Version: version,
		Out: stdout, Err: stderr, Sim: func(a []string, w io.Writer) int { return cmdSim(a, w, w) }})
	if err != nil {
		fmt.Fprintln(stderr, "sumi:", err)
		return 1
	}
	return 0
}

// parseSub parses a subcommand's flags: -h prints its usage on stdout and
// exits 0; a bad flag prints the error and the usage on stderr and exits 2.
// The flag package's own Usage would print to stderr for -h as well, so it
// is silenced and this prints the usage once, where it belongs.
func parseSub(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) (code int, ok bool) {
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fs.SetOutput(stdout)
		fmt.Fprintf(stdout, "usage of sumi %s:\n", fs.Name())
		fs.PrintDefaults()
		return 0, false
	case err != nil:
		fmt.Fprintf(stderr, "usage of sumi %s:\n", fs.Name())
		fs.PrintDefaults()
		return 2, false
	}
	return 0, true
}

// sumi serve: the tree as a read-only static site.
// cmdCtl sends one command (its words) or, with "-", one per stdin line,
// to the running sumi whose tree holds the working directory.
func cmdCtl(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ctl", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "structured output")
	pid := fs.Int("pid", 0, "the sumi to talk to, when several run")
	list := fs.Bool("list", false, "list the running instances")
	if code, ok := parseSub(fs, args, stdout, stderr); !ok {
		return code
	}
	all, err := ctl.Running()
	if err != nil {
		fmt.Fprintln(stderr, "sumi ctl:", err)
		return 1
	}
	if *list {
		for _, i := range all {
			fmt.Fprintf(stdout, "%d %s %s\n", i.PID, i.Addr, i.Dir)
		}
		return 0
	}
	var lines []string
	switch rest := fs.Args(); {
	case len(rest) == 1 && rest[0] == "-":
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
	case len(rest) > 0:
		lines = []string{ctl.Line(rest)}
	default:
		fmt.Fprintln(stderr, "sumi ctl: no command (try: sumi ctl help)")
		return 2
	}
	cwd, _ := os.Getwd()
	in, err := ctl.Pick(all, *pid, cwd)
	if err != nil {
		fmt.Fprintln(stderr, "sumi ctl:", err)
		return 1
	}
	ok, err := ctl.Send(in, lines, *asJSON, stdout)
	if err != nil {
		fmt.Fprintln(stderr, "sumi ctl:", err)
		return 1
	}
	if !ok {
		return 1
	}
	return 0
}

func cmdServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address; anything but loopback exposes the tree")
	spa := fs.Bool("spa", false, "serve index.html for unknown paths (single-page apps)")
	if code, ok := parseSub(fs, args, stdout, stderr); !ok {
		return code
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "sumi serve: one directory at most")
		return 2
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := static.Run(ctx, static.Config{Dir: dir, Addr: *addr, SPA: *spa, Out: stdout}); err != nil {
		fmt.Fprintln(stderr, "sumi serve:", err)
		return 1
	}
	return 0
}

// sumi tui: the terminal face. It needs the terminal on both ends, so a
// test's captured stdout never puts the real terminal into raw mode.
func cmdTUI(o opts, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	auto := fs.Bool("autosave", false, "save 2 s after typing stops; while saves fail, retry with backoff for up to 5 min")
	if code, ok := parseSub(fs, o.rest, stdout, stderr); !ok {
		return code
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "sumi tui: one directory at most")
		return 2
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	out, ok := stdout.(*os.File)
	if !ok {
		fmt.Fprintln(stderr, "sumi tui: needs a terminal on stdin and stdout")
		return 1
	}
	if err := tui.Run(tui.Config{Dir: dir, RO: o.ro, Autosave: *auto, In: os.Stdin, Out: out}); err != nil {
		fmt.Fprintln(stderr, "sumi", err)
		return 1
	}
	return 0
}

// sumi sim: estimate a transfer on the fake clock.
func cmdSim(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	spec := sim.Flags(fs)
	if code, ok := parseSub(fs, args, stdout, stderr); !ok {
		return code
	}
	s := spec()
	r, err := sim.Transfer(s)
	if err != nil {
		fmt.Fprintln(stderr, "sumi sim:", err)
		return 1
	}
	sim.Report(stdout, s, r)
	return 0
}

// sumi tunnel: shape and meter real TCP on the wall clock, same Link code.
func cmdTunnel(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tunnel", flag.ContinueOnError)
	link := sim.LinkFlags(fs)
	listen := fs.String("listen", "127.0.0.1:9000", "local address")
	to := fs.String("to", "", "upstream host:port")
	if code, ok := parseSub(fs, args, stdout, stderr); !ok {
		return code
	}
	if *to == "" {
		fmt.Fprintln(stderr, "sumi tunnel: -to is required")
		return 2
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(stderr, "sumi tunnel:", err)
		return 1
	}
	lat, bps, win := link()
	l := &netsim.Link{Latency: lat, BitsPerSec: bps, Window: win}
	go func() {
		for range time.Tick(2 * time.Second) {
			fmt.Fprintf(stdout, "up %d B · down %d B\n", l.Up.Bytes(), l.Down.Bytes())
		}
	}()
	fmt.Fprintf(stdout, "tunnel %s → %s at %g Mbit/s, %v\n", *listen, *to, float64(bps)/1e6, lat)
	l.Forward(ln, *to)
	return 1
}
