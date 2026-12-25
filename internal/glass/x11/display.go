// Package x11 opens a glass window on an X server, speaking the core
// protocol itself over a unix socket or TCP.
package x11

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// display is a parsed DISPLAY: where to connect, which display and
// screen.
type display struct {
	network, addr string // for net.Dial
	host          string // as written, "" or "unix" for local
	number        string // the display number, as Xauthority stores it
	screen        int
	alt           string // a second unix address to try: Linux's abstract socket
}

var errDisplay = errors.New("x11: bad DISPLAY")

// parseDisplay reads DISPLAY: [host]:display[.screen], unix:display,
// a socket path such as /tmp/launch-x/org.xquartz:0 (macOS), or
// [v6addr]:display.
func parseDisplay(s string) (display, error) {
	var d display
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return d, fmt.Errorf("%w %q", errDisplay, s)
	}
	host, rest := s[:i], s[i+1:]
	num, scr, hasScreen := strings.Cut(rest, ".")
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 || n > 65535-6000 {
		return d, fmt.Errorf("%w %q", errDisplay, s)
	}
	if hasScreen {
		if d.screen, err = strconv.Atoi(scr); err != nil || d.screen < 0 || d.screen > 255 {
			return d, fmt.Errorf("%w %q", errDisplay, s)
		}
	}
	d.host, d.number = host, num
	switch {
	case strings.HasPrefix(host, "/"):
		d.network, d.addr = "unix", host
		d.host = ""
	case host == "" || host == "unix":
		d.network, d.addr = "unix", "/tmp/.X11-unix/X"+num
		d.alt = "@/tmp/.X11-unix/X" + num
		d.host = ""
	default:
		h := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		d.network, d.addr = "tcp", net.JoinHostPort(h, strconv.Itoa(6000+n))
	}
	return d, nil
}

// dialTimeout bounds connecting, so a dead display fails fast.
const dialTimeout = 5 * time.Second

func (d display) dial() (net.Conn, error) {
	c, err := net.DialTimeout(d.network, d.addr, dialTimeout)
	if err != nil && d.alt != "" {
		if c2, err2 := net.DialTimeout("unix", d.alt, dialTimeout); err2 == nil {
			return c2, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("x11: %w", err)
	}
	return c, nil
}
