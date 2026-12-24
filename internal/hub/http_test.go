package hub

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServeHTTP(t *testing.T) {
	h := New()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	br := bufio.NewReader(resp.Body)
	read := func() string {
		var b strings.Builder
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				t.Fatalf("read: %v (have %q)", err, b.String())
			}
			if l == "\n" {
				return b.String()
			}
			b.WriteString(l)
		}
	}
	if got := read(); got != "retry: 1000\n" {
		t.Fatalf("first frame %q", got)
	}
	for deadline := time.Now().Add(5 * time.Second); h.Len() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never subscribed")
		}
	}
	h.Publish("docs/a.md")
	h.Publish("new\nline.md") // a newline must not split the event
	if got := read(); got != "event: fs\ndata: docs/a.md\n" {
		t.Fatalf("frame %q", got)
	}
	if got := read(); got != "event: fs\ndata: \"new\\nline.md\"\n" {
		t.Fatalf("frame %q", got)
	}
	// The bubble test covers when a client is dropped; here, what it sees.
	h.mu.Lock()
	var s *Sub
	for x := range h.subs {
		s = x
	}
	h.mu.Unlock()
	h.drop(s)
	if got := read(); got != "event: fs\ndata: .\n" {
		t.Fatalf("frame after drop %q", got)
	}
	if _, err := br.ReadString('\n'); err == nil {
		t.Fatal("stream continued after the drop")
	}

	// Close ends open streams at once.
	resp2, err := http.Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	br = bufio.NewReader(resp2.Body)
	if got := read(); got != "retry: 1000\n" {
		t.Fatalf("first frame %q", got)
	}
	h.Send(Event{"reload", "s1"})
	if got := read(); got != "event: reload\ndata: s1\n" {
		t.Fatalf("reload frame %q", got)
	}
	h.Close()
	if _, err := br.ReadString('\n'); err == nil {
		t.Fatal("stream continued after Close")
	}
	resp2.Body.Close()

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/events", nil))
	if w.Code != 405 {
		t.Fatalf("POST: %d", w.Code)
	}
}
