package launch

import (
	"bytes"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCommand(t *testing.T) {
	const u = "http://127.0.0.1:1/?t=X"
	cases := map[string][]string{
		"linux":   {"xdg-open", u},
		"freebsd": {"xdg-open", u},
		"openbsd": {"xdg-open", u},
		"netbsd":  {"xdg-open", u},
		"darwin":  {"open", u},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", u},
		"plan9":   nil,
		"js":      nil,
	}
	for goos, want := range cases {
		if got := Command(goos, u); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

func TestAnnounce(t *testing.T) {
	defer func(f func([]string) error) { start = f }(start)
	if Command(runtime.GOOS, "u") == nil {
		t.Skip("no opener on " + runtime.GOOS)
	}
	const u = "http://127.0.0.1:1/?t=X"
	var launched [][]string
	start = func(argv []string) error { launched = append(launched, argv); return errors.New("no xdg-open here") }

	var b bytes.Buffer
	Announce(&b, u, true)
	if b.String() != u+"\n" || len(launched) != 0 {
		t.Fatalf("-no-open: printed %q, launched %v", b.String(), launched)
	}
	b.Reset()
	Announce(&b, u, false) // must not panic or exit
	if !strings.HasPrefix(b.String(), u+"\n") || !strings.Contains(b.String(), "warning: could not open a browser") || len(launched) != 1 {
		t.Fatalf("failed launch: printed %q, launched %v", b.String(), launched)
	}
}

func TestRealStartFailureIsAnError(t *testing.T) {
	if err := start([]string{"/nonexistent/sumi-opener"}); err == nil {
		t.Fatal("starting a missing opener succeeded")
	}
}
