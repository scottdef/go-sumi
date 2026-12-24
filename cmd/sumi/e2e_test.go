//go:build unix

package main

import (
	"bufio"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestEndToEnd builds the real binary and drives it like a browser would.
func TestEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "sumi")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hello.md"), []byte("# hello\n"), 0o644)

	cmd := exec.Command(bin, "-no-open", dir)
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	re := regexp.MustCompile(`^http://127\.0\.0\.1:\d+/\?t=[A-Z2-7]{26}$`)
	sc := bufio.NewScanner(stdout)
	url := ""
	for url == "" && sc.Scan() {
		if re.MatchString(sc.Text()) {
			url = sc.Text()
		}
	}
	if url == "" {
		t.Fatal("no URL on stdout")
	}
	go io.Copy(io.Discard, stdout)
	base := url[:strings.Index(url, "/?")]

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	do := func(method, path, body string, hdr ...string) (*http.Response, string) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		if path == url[len(base):] {
			req.URL, _ = req.URL.Parse(url)
		}
		if method != "GET" {
			req.Header.Set("X-Sumi", "1")
		}
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}

	if resp, body := do("GET", url[len(base):], ""); resp.StatusCode != 200 || !strings.Contains(body, `id="tree"`) {
		t.Fatalf("handshake: %d", resp.StatusCode)
	}
	if _, body := do("GET", "/api/ls?p=.", ""); !strings.Contains(body, " hello.md\n") {
		t.Fatalf("ls: %q", body)
	}
	resp, _ := do("PUT", "/f/notes.txt", "first", "If-None-Match", "*")
	tag := resp.Header.Get("ETag")
	if resp.StatusCode != 201 || tag == "" {
		t.Fatalf("create: %d %q", resp.StatusCode, tag)
	}
	resp, body := do("GET", "/f/notes.txt", "")
	if body != "first" || resp.Header.Get("ETag") != tag {
		t.Fatalf("get: %q etag %q, want %q", body, resp.Header.Get("ETag"), tag)
	}
	if resp, _ := do("GET", "/f/notes.txt", "", "If-None-Match", tag); resp.StatusCode != 304 {
		t.Fatalf("revalidate: %d", resp.StatusCode)
	}
	resp, _ = do("PUT", "/f/notes.txt", "second", "If-Match", tag)
	tag2 := resp.Header.Get("ETag")
	if resp.StatusCode != 204 || tag2 == tag {
		t.Fatalf("save: %d %q", resp.StatusCode, tag2)
	}
	if resp, _ := do("PUT", "/f/notes.txt", "lost", "If-Match", tag); resp.StatusCode != 412 {
		t.Fatalf("stale save: %d", resp.StatusCode)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(b) != "second" {
		t.Fatalf("on disk: %q", b)
	}

	t0 := time.Now()
	cmd.Process.Signal(syscall.SIGINT)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("exit after SIGINT: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("still running 2 s after SIGINT")
	}
	t.Logf("exit 0, %v after SIGINT", time.Since(t0).Round(time.Millisecond))
}
