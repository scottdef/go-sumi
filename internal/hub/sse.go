package hub

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Buffer is how many events a subscriber may fall behind before it is
// dropped. A dropped page reconnects and reloads everything, which is
// cheaper than letting one stalled tab hold memory for all.
const Buffer = 64

// Event is one server-sent event: "fs" with a changed path, or "reload"
// with the preview session that should reload.
type Event struct{ Name, Data string }

// Sub is one subscriber. C carries events; Gone closes when the hub drops it.
type Sub struct {
	C    <-chan Event
	Gone <-chan struct{}
	c    chan Event
	gone chan struct{}
}

// Hub fans events out to subscribers without ever blocking the publisher.
type Hub struct {
	mu     sync.Mutex
	subs   map[*Sub]struct{}
	closed chan struct{}
	once   sync.Once
}

func New() *Hub { return &Hub{subs: map[*Sub]struct{}{}, closed: make(chan struct{})} }

// Close ends every stream, so shutdown need not wait out open pages.
func (h *Hub) Close() { h.once.Do(func() { close(h.closed) }) }

func (h *Hub) Subscribe() *Sub {
	c, gone := make(chan Event, Buffer), make(chan struct{})
	s := &Sub{C: c, Gone: gone, c: c, gone: gone}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Unsubscribe removes s. C is never closed (a send could race a close);
// readers stop on Gone or on their own context.
func (h *Hub) Unsubscribe(s *Sub) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// Len is the number of subscribers.
func (h *Hub) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Publish sends an "fs" event for path p.
func (h *Hub) Publish(p string) { h.Send(Event{"fs", p}) }

// Send offers e to every subscriber. One whose buffer is full is dropped.
// The lock is not held across the sends.
func (h *Hub) Send(e Event) {
	h.mu.Lock()
	subs := make([]*Sub, 0, len(h.subs))
	for s := range h.subs {
		subs = append(subs, s)
	}
	h.mu.Unlock()
	for _, s := range subs {
		select {
		case s.c <- e:
		default:
			h.drop(s)
		}
	}
}

func (h *Hub) drop(s *Sub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		close(s.gone)
	}
}

// Feed publishes every path of every batch, typically from Coalesce, until
// batches closes.
func (h *Hub) Feed(batches <-chan []string) {
	for b := range batches {
		for _, p := range b {
			h.Publish(p)
		}
	}
}

// Quote writes a name the way /api/ls does: bare unless it holds a space,
// a quote at the start or anything unprintable, so one event stays one line.
func Quote(n string) string {
	if strings.HasPrefix(n, `"`) || strings.ContainsFunc(n, func(r rune) bool { return r == ' ' || !unicode.IsPrint(r) }) {
		return strconv.Quote(n)
	}
	return n
}

// ServeHTTP is GET /events: a text/event-stream of "event: fs" with the
// changed path as data, and "event: reload" with a preview session. When
// the hub drops this client it sends the path "." (everything) and ends;
// EventSource reconnects after retry.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s := h.Subscribe()
	defer h.Unsubscribe(s)
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")
	rc := http.NewResponseController(w)
	io.WriteString(w, "retry: 1000\n\n")
	if rc.Flush() != nil {
		return
	}
	for {
		select {
		case e := <-s.C:
			if writeEvent(w, e) != nil || rc.Flush() != nil {
				return
			}
		case <-s.Gone:
			writeEvent(w, Event{"fs", "."})
			rc.Flush()
			return
		case <-h.closed:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func writeEvent(w io.Writer, e Event) error {
	_, err := io.WriteString(w, "event: "+e.Name+"\ndata: "+Quote(e.Data)+"\n\n")
	return err
}
