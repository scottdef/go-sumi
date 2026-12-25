package x11

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
)

// Xauthority families.
const (
	familyInternet  = 0
	familyInternet6 = 6
	familyLocal     = 256
	familyWild      = 65535
)

const cookieName = "MIT-MAGIC-COOKIE-1"

// maxAuthFile bounds what is read of an Xauthority file.
const maxAuthFile = 1 << 20

type authEntry struct {
	family                      uint16
	address, number, name, data []byte
}

// parseXauth reads every entry of an Xauthority file: big-endian
// family, then four length-prefixed byte strings. A truncated tail is
// dropped.
func parseXauth(b []byte) []authEntry {
	var out []authEntry
	for len(b) >= 2 {
		e := authEntry{family: binary.BigEndian.Uint16(b)}
		b = b[2:]
		ok := true
		for _, f := range []*[]byte{&e.address, &e.number, &e.name, &e.data} {
			if len(b) < 2 {
				ok = false
				break
			}
			n := int(binary.BigEndian.Uint16(b))
			if len(b) < 2+n {
				ok = false
				break
			}
			*f, b = b[2:2+n], b[2+n:]
		}
		if !ok {
			break
		}
		out = append(out, e)
	}
	return out
}

// pickCookie finds the MIT-MAGIC-COOKIE-1 for display d among entries,
// as libXau does: the entry's display number must match or be empty,
// and its address must name this machine for local connections, or the
// server's address for TCP.
func pickCookie(entries []authEntry, d display, hostname string, ip net.IP) []byte {
	for _, e := range entries {
		if string(e.name) != cookieName || len(e.number) > 0 && string(e.number) != d.number {
			continue
		}
		switch e.family {
		case familyWild:
		case familyLocal:
			local := d.network == "unix" || d.host == "localhost" || ip != nil && ip.IsLoopback()
			if !local || string(e.address) != hostname {
				continue
			}
		case familyInternet, familyInternet6:
			if ip == nil || !net.IP(e.address).Equal(ip) {
				continue
			}
		default:
			continue
		}
		return e.data
	}
	return nil
}

// cookie returns the cookie for d from $XAUTHORITY or ~/.Xauthority, or
// nil if there is none, and the server may need none (xhost, Xephyr -ac).
// The file is the user's own X configuration, named by their environment
// as every X client reads it; it is not a path from sumi's UI.
func cookie(d display, remote net.Addr) ([]byte, error) {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil
		}
		path = filepath.Join(home, ".Xauthority")
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxAuthFile))
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	var ip net.IP
	if a, ok := remote.(*net.TCPAddr); ok {
		ip = a.IP
	}
	return pickCookie(parseXauth(b), d, hostname, ip), nil
}
