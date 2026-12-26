//go:build glass

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"

	"sumi/internal/glass/devdraw"
	"sumi/internal/glass/fb"
	"sumi/internal/glass/font"
	"sumi/internal/glass/gdi"
	"sumi/internal/glass/layout"
	"sumi/internal/glass/screen"
	"sumi/internal/glass/viewer"
	"sumi/internal/glass/wayland"
	"sumi/internal/glass/x11"
)

const glassBuilt = true

// fontCache bounds the rasterized glyphs kept between frames.
const fontCache = 2 << 20

// sumi glass: the documents in sumi's own renderer, with no browser: on
// Wayland, X11, a console framebuffer, Plan 9's rio or Windows.
func cmdGlass(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("glass", flag.ContinueOnError)
	backend := fs.String("backend", "auto", "auto, wayland, x11, fb, draw (Plan 9), gdi (Windows), or headless (draws nowhere; keys from stdin; for gates)")
	fbN := fs.Int("fb", 0, "framebuffer `N` for -backend fb: /dev/fbN")
	size := fs.String("size", "1024x768", "window `WxH` for wayland, x11, gdi and headless")
	licenses := fs.Bool("licenses", false, "print the embedded fonts' license and exit")
	if code, ok := parseSub(fs, args, stdout, stderr); !ok {
		return code
	}
	if *licenses {
		fmt.Fprint(stdout, font.License())
		return 0
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "sumi glass: one file or directory at most")
		return 2
	}
	w, h, err := parseSize(*size)
	if err != nil {
		fmt.Fprintln(stderr, "sumi glass:", err)
		return 2
	}
	arg := fs.Arg(0)
	dir, start := viewer.StartPath(arg, arg == "" || isDir(arg))
	set, err := font.Go()
	if err != nil {
		fmt.Fprintln(stderr, "sumi glass:", err)
		return 1
	}
	cfg := viewer.Config{Dir: dir, Start: start, Fonts: layout.GoFonts(set, font.NewCache(fontCache)), Warn: stderr, Watch: true}
	show := func(scr screen.Screen) error { return viewer.Run(cfg, scr) }

	title := "sumi glass — " + titleOf(arg)
	b := *backend
	auto := b == "auto"
	if auto {
		b = autoBackend(runtime.GOOS, os.Getenv)
	}
	switch b {
	case "wayland":
		win, err := wayland.Open("", title, w, h)
		if err != nil && auto && os.Getenv("DISPLAY") != "" {
			// XWayland is there: say why, and use it.
			fmt.Fprintln(stderr, "sumi glass:", err, "— trying X11")
			return glassX11(stderr, title, w, h, show)
		}
		if err == nil {
			defer win.Close()
			err = show(win)
		}
		return glassErr(stderr, err)
	case "x11":
		return glassX11(stderr, title, w, h, show)
	case "fb":
		return glassErr(stderr, fb.Run(*fbN, show))
	case "draw":
		win, err := devdraw.Open(title)
		if err == nil {
			defer win.Close()
			err = show(win)
		}
		return glassErr(stderr, err)
	case "gdi":
		win, err := gdi.Open(title, w, h)
		if err == nil {
			defer win.Close()
			err = show(win)
		}
		return glassErr(stderr, err)
	case "headless":
		scr := screen.NewHeadless(w, h, os.Stdin)
		defer scr.Close()
		return glassErr(stderr, show(scr))
	}
	fmt.Fprintf(stderr, "sumi glass: unknown backend %q (auto, wayland, x11, fb, draw, gdi, headless)\n", b)
	return 2
}

// autoBackend picks the screen the system has: its own on Windows and
// Plan 9; elsewhere Wayland, then X11, then the console framebuffer.
func autoBackend(goos string, getenv func(string) string) string {
	switch {
	case goos == "windows":
		return "gdi"
	case goos == "plan9":
		return "draw"
	case getenv("WAYLAND_DISPLAY") != "":
		return "wayland"
	case getenv("DISPLAY") != "":
		return "x11"
	}
	return "fb"
}

func glassX11(stderr io.Writer, title string, w, h int, show func(screen.Screen) error) int {
	win, err := x11.Open(os.Getenv("DISPLAY"), title, w, h)
	if err == nil {
		defer win.Close()
		err = show(win)
	}
	return glassErr(stderr, err)
}

func titleOf(arg string) string {
	if arg == "" {
		return "."
	}
	return arg
}

func glassErr(stderr io.Writer, err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(stderr, "sumi glass:", err)
	if errors.Is(err, os.ErrPermission) {
		fmt.Fprintln(stderr, "sumi glass: a framebuffer usually needs the video group; under X, use -backend x11")
	}
	return 1
}

func parseSize(s string) (int, int, error) {
	ws, hs, ok := strings.Cut(s, "x")
	w, err1 := strconv.Atoi(ws)
	h, err2 := strconv.Atoi(hs)
	if !ok || err1 != nil || err2 != nil || w < 64 || h < 64 || w > 16384 || h > 16384 {
		return 0, 0, fmt.Errorf("-size wants WxH between 64 and 16384, got %q", s)
	}
	return w, h, nil
}
