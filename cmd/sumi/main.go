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
	"slices"
	"syscall"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
	"sumi/internal/ctl"
	"sumi/internal/netsim"
	"sumi/internal/sim"
	"sumi/internal/static"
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
		fmt.Fprintf(stdout, "sumi %s synctest=%v\n", version, bubble.Available)
		return 0
	case "serve":
		return cmdServe(o.rest, stdout, stderr)
	case "tui":
		fmt.Fprintln(stderr, "sumi tui: arrives in P4")
		return 2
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

// parseSub parses a subcommand's flags: -h prints its usage and exits 0,
// a bad flag exits 2.
func parseSub(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) (code int, ok bool) {
	fs.SetOutput(stderr)
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		return 0, false
	case err != nil:
		return 2, false
	}
	return 0, true
}

type linkFlags struct {
	mbit    *float64
	latency *time.Duration
	window  *int
}

func addLink(fs *flag.FlagSet) linkFlags {
	return linkFlags{
		fs.Float64("mbit", 10, "bottleneck rate, Mbit/s each way (0 = unlimited)"),
		fs.Duration("latency", 50*time.Millisecond, "one-way latency"),
		fs.Int("window", 256, "per-connection window, KiB"),
	}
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

// sumi sim: estimate a transfer on the fake clock.
func cmdSim(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	lf := addLink(fs)
	mib := fs.Float64("mib", 10, "MiB per client")
	clients := fs.Int("clients", 1, "concurrent clients sharing the link")
	if code, ok := parseSub(fs, args, stdout, stderr); !ok {
		return code
	}
	s := sim.Spec{Latency: *lf.latency, BitsPerSec: int64(*lf.mbit * 1e6), Window: *lf.window << 10,
		Clients: *clients, Size: int64(*mib * (1 << 20))}
	r, err := sim.Transfer(s)
	if err != nil {
		fmt.Fprintln(stderr, "sumi sim:", err)
		return 1
	}
	fmt.Fprintf(stdout, "link      %g Mbit/s · %v one-way · window %d KiB · %d client(s) × %g MiB\n",
		*lf.mbit, *lf.latency, *lf.window, *clients, *mib)
	fmt.Fprintf(stdout, "estimate  %v until the last client finished\n", r.Virtual.Round(time.Millisecond))
	if *clients > 1 {
		slices.Sort(r.Clients)
		fmt.Fprintf(stdout, "clients   first %v · median %v · last %v\n", r.Clients[0].Round(time.Millisecond),
			r.Clients[len(r.Clients)/2].Round(time.Millisecond), r.Clients[len(r.Clients)-1].Round(time.Millisecond))
	}
	fmt.Fprintf(stdout, "moved     %.1f MiB\n", float64(r.Bytes)/(1<<20))
	fmt.Fprintf(stdout, "cost      real %v · cpu %v · alloc %.1f MiB · peak RSS %.1f MiB\n",
		r.Real.Round(time.Millisecond), r.CPU.Round(time.Millisecond), float64(r.Alloc)/(1<<20), float64(budget.PeakKiB())/1024)
	return 0
}

// sumi tunnel: shape and meter real TCP on the wall clock, same Link code.
func cmdTunnel(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tunnel", flag.ContinueOnError)
	lf := addLink(fs)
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
	l := &netsim.Link{Latency: *lf.latency, BitsPerSec: int64(*lf.mbit * 1e6), Window: *lf.window << 10}
	go func() {
		for range time.Tick(2 * time.Second) {
			fmt.Fprintf(stdout, "up %d B · down %d B\n", l.Up.Bytes(), l.Down.Bytes())
		}
	}()
	fmt.Fprintf(stdout, "tunnel %s → %s at %g Mbit/s, %v\n", *listen, *to, *lf.mbit, *lf.latency)
	for {
		c, err := ln.Accept()
		if err != nil {
			return 1
		}
		go func() {
			u, err := net.Dial("tcp", *to)
			if err != nil {
				c.Close()
				return
			}
			l.Splice(c, u)
		}()
	}
}
