package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"slices"
	"time"

	"sumi/internal/bubble"
	"sumi/internal/budget"
	"sumi/internal/netsim"
	"sumi/internal/root"
	"sumi/internal/sim"
)

var version = "dev"

func main() {
	budget.Apply(20) // soft heap limit; + code pages stays under the 32 MiB ceiling
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "sim":
			os.Exit(cmdSim(os.Args[2:]))
		case "tunnel":
			os.Exit(cmdTunnel(os.Args[2:]))
		case "version":
			fmt.Printf("sumi %s synctest=%v\n", version, bubble.Available)
			return
		}
	}
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	r, err := root.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sumi:", err)
		os.Exit(1)
	}
	defer r.Close()
	fmt.Printf("sumi %s: %s (workbench arrives in P1)\n", version, dir)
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

// sumi sim: estimate a transfer on the fake clock.
func cmdSim(args []string) int {
	fs := flag.NewFlagSet("sim", flag.ExitOnError)
	lf := addLink(fs)
	mib := fs.Float64("mib", 10, "MiB per client")
	clients := fs.Int("clients", 1, "concurrent clients sharing the link")
	fs.Parse(args)
	s := sim.Spec{Latency: *lf.latency, BitsPerSec: int64(*lf.mbit * 1e6), Window: *lf.window << 10,
		Clients: *clients, Size: int64(*mib * (1 << 20))}
	r, err := sim.Transfer(s)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sumi sim:", err)
		return 1
	}
	fmt.Printf("link      %g Mbit/s · %v one-way · window %d KiB · %d client(s) × %g MiB\n",
		*lf.mbit, *lf.latency, *lf.window, *clients, *mib)
	fmt.Printf("estimate  %v until the last client finished\n", r.Virtual.Round(time.Millisecond))
	if *clients > 1 {
		slices.Sort(r.Clients)
		fmt.Printf("clients   first %v · median %v · last %v\n", r.Clients[0].Round(time.Millisecond),
			r.Clients[len(r.Clients)/2].Round(time.Millisecond), r.Clients[len(r.Clients)-1].Round(time.Millisecond))
	}
	fmt.Printf("moved     %.1f MiB\n", float64(r.Bytes)/(1<<20))
	fmt.Printf("cost      real %v · cpu %v · alloc %.1f MiB · peak RSS %.1f MiB\n",
		r.Real.Round(time.Millisecond), r.CPU.Round(time.Millisecond), float64(r.Alloc)/(1<<20), float64(budget.PeakKiB())/1024)
	return 0
}

// sumi tunnel: shape and meter real TCP on the wall clock, same Link code.
func cmdTunnel(args []string) int {
	fs := flag.NewFlagSet("tunnel", flag.ExitOnError)
	lf := addLink(fs)
	listen := fs.String("listen", "127.0.0.1:9000", "local address")
	to := fs.String("to", "", "upstream host:port")
	fs.Parse(args)
	if *to == "" {
		fmt.Fprintln(os.Stderr, "sumi tunnel: -to is required")
		return 2
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sumi tunnel:", err)
		return 1
	}
	l := &netsim.Link{Latency: *lf.latency, BitsPerSec: int64(*lf.mbit * 1e6), Window: *lf.window << 10}
	go func() {
		for range time.Tick(2 * time.Second) {
			fmt.Printf("up %d B · down %d B\n", l.Up.Bytes(), l.Down.Bytes())
		}
	}()
	fmt.Printf("tunnel %s → %s at %g Mbit/s, %v\n", *listen, *to, *lf.mbit, *lf.latency)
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
