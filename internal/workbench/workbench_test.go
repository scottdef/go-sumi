package workbench

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// In-process: Run serves, the handshake works, cancel stops it in time.
func TestRunAndShutdown(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("# a\n"), 0o644)
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Config{Dir: dir, NoOpen: true, Version: "test", Out: pw}); pw.Close() }()

	url := ""
	sc := bufio.NewScanner(pr)
	re := regexp.MustCompile(`^http://127\.0\.0\.1:\d+/\?t=[A-Z2-7]{26}$`)
	for url == "" && sc.Scan() {
		if re.MatchString(sc.Text()) {
			url = sc.Text()
		}
	}
	go io.Copy(io.Discard, pr)
	if url == "" {
		t.Fatal("no URL printed")
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `id="tree"`) || resp.Request.URL.RawQuery != "" {
		t.Fatalf("after handshake: %d at %v", resp.StatusCode, resp.Request.URL)
	}
	base := strings.TrimSuffix(url[:strings.Index(url, "?")], "/")
	resp, err = c.Get(base + "/api/ls?p=.")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), " a.md\n") {
		t.Fatalf("ls: %q", body)
	}
	resp, _ = http.Get(base + "/api/ls?p=.") // no cookie
	if resp.StatusCode != 403 {
		t.Fatalf("ls without the cookie: %d", resp.StatusCode)
	}
	resp.Body.Close()

	t0 := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(ShutdownWait + time.Second):
		t.Fatal("Run did not return after cancel")
	}
	t.Logf("shut down in %v", time.Since(t0))
}

func TestRunBadDir(t *testing.T) {
	if err := Run(context.Background(), Config{Dir: filepath.Join(t.TempDir(), "nope"), Out: io.Discard}); err == nil {
		t.Fatal("Run on a missing dir succeeded")
	}
}
