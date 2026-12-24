// Package launch opens a URL in the host's browser, as a convenience only:
// the URL is always printed, and a failed launch is a warning.
package launch

import (
	"fmt"
	"io"
	"os/exec"
	"runtime"
)

// Command is the argv that opens url on goos, or nil where there is no
// standard opener. The URL is one argument, never passed through a shell.
func Command(goos, url string) []string {
	switch goos {
	case "darwin", "ios":
		return []string{"open", url}
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler", url}
	case "linux", "android", "freebsd", "openbsd", "netbsd", "dragonfly", "solaris", "illumos", "aix":
		return []string{"xdg-open", url}
	}
	return nil // plan9, js, wasip1: print only
}

// start runs argv without waiting for the browser; tests replace it.
var start = func(argv []string) error {
	c := exec.Command(argv[0], argv[1:]...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait() // reap it; the opener's exit status means nothing to sumi
	return nil
}

// Announce prints url on w, then opens it unless noOpen. A launch failure
// is reported on w and otherwise ignored.
func Announce(w io.Writer, url string, noOpen bool) {
	fmt.Fprintln(w, url)
	argv := Command(runtime.GOOS, url)
	if noOpen || argv == nil {
		return
	}
	if err := start(argv); err != nil {
		fmt.Fprintf(w, "sumi: warning: could not open a browser (%v); open the URL above yourself\n", err)
	}
}
