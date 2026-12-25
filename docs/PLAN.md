# sumi — build plan for a pure-Go offline workbench

*Plan, revision 2 · 23 Dec 2026 · Go 1.24.13 + `GOEXPERIMENT=synctest` · standard library + go-echarts · seed P0 passes all tests*

*Implementation: `CLAUDE.md` (rules for Claude Code) and `docs/TASKS.md` (ordered tasks with acceptance checks).*

**sumi** (墨, ink) is one static Go binary that turns any directory into a workbench: a file explorer, a text editor, a static web server, and a side-by-side live preview of Markdown, HTML, CSS and JavaScript. It also carries a small network laboratory: simulated links running on a fake clock, for estimates, and the same link model applied to real TCP tunnels, for measurement. It needs nothing installed to run. The name is a placeholder.

### What changed in revision 2

| | Revision 1 | Revision 2 |
|---|---|---|
| Memory and storage ceiling | 1 MiB | **32 MiB** |
| HTTP | hand-written HTTP/1.1 subset on `net` | **`net/http`** (+3.5 MiB now fits) |
| UI rendering | hand-escaped strings | **`html/template`** |
| `encoding/json`, `go/format` | banned, opt-in tag | **allowed**; gofmt-on-save by default |
| Charts | CI tool only | **go-echarts inside sumi**, with `echarts.min.js` embedded for offline use |
| UPX `sumi-tiny` | 1 MB disk variant | **dropped** |
| Concurrency | — | **`GOEXPERIMENT=synctest`** in every release build: exact-time tests, `sumi sim`, `sumi tunnel`, cost estimates |
| Measurements | go1.27.5 with go.mod at 1.24 | **real go1.24.13**, built from the GitHub source release |

Five decisions shape everything below:

1. **The host's browser draws the pixels.** Running real JavaScript and CSS needs a browser engine. A pure-Go engine with JS is bigger than everything else here combined, and the dependency list rules out existing ones. sumi treats the browser as a display device, the way acme treats `/dev/draw`. Headless machines and Plan 9 get a terminal face. A pure-Go HTML/CSS renderer with no JS is Phase 5, required since D1.
2. **The standard library's HTTP stack.** At 1 MiB, `net/http` was unaffordable. At 32 MiB it costs 11% of the ceiling, and in exchange sumi gets mature parsing, Range and ETag handling, `httptest`, and a server that runs unchanged inside a synctest bubble.
3. **32 MiB is a ceiling, not a target.** CI fails at half of it, 16 MiB on disk, so growth is noticed long before the wall. Everything linked at once measures 9.81 MiB on disk and peaks at 15.3 MiB RSS under load (§1).
4. **Bubbles in the product, not just the tests.** Under Go 1.24's experiment, `synctest.Run` works in an ordinary binary. sumi uses that for deterministic concurrency tests and for estimating transfers instantly. The catch: the experiment no longer exists in Go 1.26 and later, which ties this feature to the version cap (§5.12).
5. **The build is the product.** One binary per OS and architecture, built reproducibly, with CI enforcing the size and memory budgets.

---

## 1. What Go actually costs (re-measured on go1.24.13)

The toolchain was **go1.24.13 built from source** with `scripts/toolchain.sh`, because the module proxy was unreachable here. Builds used `CGO_ENABLED=0 -trimpath -ldflags='-s -w -buildid='` on linux/amd64, and RSS was read from `/proc/<pid>/status` with `GOMAXPROCS=2`. `exp/bench/run.sh` reproduces the table.

| Program | Disk, stripped | Total RSS | Private RSS (`RssAnon`) |
|---|---:|---:|---:|
| hello world, `os` only | 1.15 MiB | 1.73 MiB | 0.59 MiB |
| HTTP/1.1 responder on bare `net` (rev 1's approach) | 1.77 MiB | 2.49 MiB | 0.80 MiB |
| `net/http` minimal | 5.26 MiB | 5.61 MiB | 1.07 MiB |
| `net/http` + `html/template` | 7.63 MiB | 7.73 MiB | 1.14 MiB |
| **upper bound:** `net/http` + `html/template` + json + go/format + regexp + gzip + image/{png,jpeg,gif} + crypto/rand + flag + fmt + os/exec + os.Root | 8.63 MiB | — | — |
| ↳ + go-echarts + embedded `echarts.min.js` (1.0 MB) | 9.81 MiB | — | — |
| ↳ + `testing/synctest` under the experiment | **9.81 MiB** (+4 KiB) | idle **7.75 MiB** | idle 1.03 MiB |
| ↳ same, after 200 mixed requests (templates, JSON, gzip, charts, bubble) | | **14.30 MiB**, peak 15.27 | 5.23 MiB |
| ↳ same, streaming one 100 MiB file, then eight at once | | 13.97 MiB (no growth) | 4.90 MiB |
| **seed P0** (root, guard, budget, bubble, netsim, sim, tunnel CLI) | **5.86 MiB** | | |
| seed P0 built without the experiment | 3.26 MiB | | |

The plain seed build is smaller only because, with the bubble stubbed out, the linker drops the simulator and the `net/http` code it pulls in. Once P1 links `net/http` for the workbench itself, the experiment costs about 4 KiB.

### Budgets

| Metric, linux/amd64 | Ceiling | CI gate | Measured |
|---|---:|---:|---:|
| binary on disk | 32 MiB | **16 MiB** | 5.86 MiB seed · 9.81 MiB upper bound |
| total RSS, idle | 32 MiB | 12 MiB | 7.75 MiB upper bound |
| total RSS, peak under the scripted load | 32 MiB | 24 MiB | 15.27 MiB |
| RSS growth while streaming a 100 MiB file | — | 0 | 0 |
| `sumi sim` peak RSS | 32 MiB | 24 MiB | 17.6 MiB (64 clients, 1 GiB simulated) |
| soft heap limit (`GOMEMLIMIT`) | 20 MiB | | heap plus code pages stays under the ceiling |
| `GOMAXPROCS` | 2 | | |

**On "minimum 2 cores per type":** I've read this as "runs comfortably on a 2-core machine and never runs Go code on more than two threads at once." `GOMAXPROCS` is pinned to 2, which matters because Go 1.24 doesn't read cgroup CPU limits; that arrived in 1.25. If "per type" meant something else, the budget table is where it would change.

### What each package costs, and the new verdicts

| Package | Adds | Rev 1 | Rev 2 |
|---|---:|---|---|
| `net/http` (vs bare `net`) | +3.5 MiB | banned | **yes** |
| `html/template` | +2.4 MiB | banned | **yes**: contextual escaping for server-rendered UI |
| `encoding/json` | +1.0 MiB | banned | **yes**: `-json` output, SSE payloads; plain text stays the default |
| `go/format` | +0.8 MiB | opt-in | **yes**: gofmt-on-save |
| go-echarts + `echarts.min.js` | +1.2 MiB | CI only | **yes**: Network pane, budget history |
| `testing/synctest` (experiment) | +4 KiB | — | **yes** (§5.12) |
| `mime` | +0.2 MiB | no | **still no**: it reads the host's mime.types files at runtime, which breaks determinism |

(Package deltas come from rev 1's go1.27 measurements, except `net/http`, `html/template`, go-echarts and synctest, which were re-measured on 1.24.13.)

---

## 2. Who draws the pixels

| | Host browser as display (P1–P3) | Terminal (P4) | Pure-Go engine, "glass" (P5) |
|---|---|---|---|
| HTML/CSS fidelity | full | text approximation | subset |
| JavaScript | full (host engine) | none | none |
| Needs on the machine | any browser | a terminal | a framebuffer or display server |
| Size cost to sumi | about 40 KiB of UI + 1 MB charts | about 150 KiB | +1–2 MiB (estimate) |
| Effort | weeks | weeks | months |

**Recommendation:** build the host-browser face first. JavaScript execution is the requirement that decides it.

**When to flip:** if "no host browser, ever" is a hard requirement, move P5 ahead of P2 and drop JS preview. P0 and P1 don't change either way.

---

## 3. Architecture

```
                      sumi — one process, GOMAXPROCS=2, GOMEMLIMIT=20 MiB
 ┌────────────────────────────────────────────────────────────────────────┐
 │ root (os.Root)            every byte into or out of the tree goes here │
 │ watch: inotify | kqueue | ReadDirectoryChangesW | poll ─► hub (SSE)    │
 │ md · hl · mimetab · ctl · charts (go-echarts)                          │
 │ net/http + guard                                                       │
 │   ├─ :P  UI origin       read/write · Host + cookie + X-Sumi           │
 │   └─ :Q  preview origin  read-only GET/HEAD · tree served at "/"       │
 │ netsim: Link = latency + shared bottleneck + window                    │
 │   ├─ on the wall clock:  sumi tunnel (real TCP, shaped and metered)    │
 │   └─ in a bubble:        sumi sim · page-load estimates · cost reports │
 │ tui (raw terminal)                  glass (P5: HTML/CSS subset → pixels)│
 └────────────────────────────────────────────────────────────────────────┘
          ▲ 127.0.0.1 only
  host browser tab:  [ tree │ editor │ <iframe src="http://127.0.0.1:Q/…"> ]
```

```
sumi [dir]                       workbench on dir (default .) in the host browser
sumi serve [-addr :8080] [dir]   static web server only; read-only; LAN only if asked
sumi tui [dir]                   terminal face
sumi ctl <command> [args…]       talk to a running sumi (-json for structured output)
sumi sim [link flags] [-clients N] [-mib M]          estimate on the fake clock   [P0 ✓]
sumi tunnel -listen A -to B [link flags]             shape and meter real TCP     [P0 ✓]
sumi version                     prints synctest=true|false
link flags: -mbit  -latency  -window
```

---

## 4. Repository layout

```
sumi/
├── go.mod                 module sumi · go 1.24 · one require (go-echarts) from P3
├── cmd/sumi/              subcommands: (workbench), sim, tunnel, version          [P0 ✓]
├── internal/
│   ├── root/              os.Root + shims for what 1.24 lacks                     [P0 ✓]
│   ├── guard/             Host + cookie + X-Sumi middleware for net/http          [P0 ✓]
│   ├── budget/            GOMAXPROCS, memory limit, RSS, peak RSS, CPU time       [P0 ✓]
│   ├── bubble/            synctest.Run wrapper; stub without the experiment       [P0 ✓]
│   ├── netsim/            Link, Splice, Pipe, Listener, Meter                     [P0 ✓]
│   ├── sim/               Transfer: real net/http over netsim in a bubble          [P0 ✓]
│   ├── hub/               Coalesce (exact-time tested) · SSE fan-out              [Coalesce ✓]
│   ├── mimetab/           about 40 extensions → types (deterministic)
│   ├── ui/                index.html · sumi.js · sumi.css, embedded
│   ├── preview/           read-only origin, headers, Markdown page wrapper
│   ├── md/  hl/  watch/  ctl/  tui/  charts/  glass/
├── tools/sizegate/        fails CI when a binary exceeds budget.txt               [P0 ✓]
├── exp/bench/             own go.mod · reproduces §1                              [✓]
├── scripts/               build.sh ✓ · toolchain.sh ✓ · fuzz.sh ✓ · record-budget.sh ✓
├── .github/workflows/     ci.yml ✓ · budget-alert.yml ✓ · release.yml ✓
├── infra/github.tf        repo, label, branch protection
└── budget.txt             16 MiB gates per target                                 [P0 ✓]
```

The hand-written `httpd` package from revision 1 is gone, replaced by `guard` on top of `net/http`.

---

## 5. Subsystems

### 5.1 `root`: the only way to the disk

Go 1.24's `os.Root` confines file operations to one directory. In 1.24 it offers `Open`, `Create`, `OpenFile`, `OpenRoot`, `Mkdir`, `Remove`, `Stat`, `Lstat`, `FS`, `Close` and `Name`. Go 1.25 added twelve more, including `Rename`, `MkdirAll`, `RemoveAll`, `ReadFile` and `WriteFile`. `root` fills those gaps:

- **`MkdirAll`** calls `Root.Mkdir` on each component, so escape checks still apply.
- **`WriteFrom`** streams the request body into a temp file through the Root, fsyncs it, then renames it over the target. Saves are atomic, and memory stays flat at any file size.
- **`RemoveAll`** walks `Root.FS()` bottom-up. In the UI, delete means "move to `.sumi-trash/`".
- **`Clean`** rejects `\`, which `fs.ValidPath` accepts but Windows treats as a separator.
- **`Rename`** uses a build-tag pair that switches to `Root.Rename` once the cap reaches 1.25:

```go
//go:build !go1.25

package root

import (
	"errors"
	"os"
	"path"
	"path/filepath"
)

// rename: os.Root has no Rename before go1.25. Check both parent dirs
// through the Root (it refuses any symlink that escapes), then rename by
// OS path. Residual risk: a symlink swapped in between check and rename.
func (t *Root) rename(from, to string) error {
	for _, d := range []string{path.Dir(from), path.Dir(to)} {
		fi, err := t.r.Stat(d)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return errors.New("root: parent is not a directory: " + d)
		}
	}
	return os.Rename(
		filepath.Join(t.dir, filepath.FromSlash(from)),
		filepath.Join(t.dir, filepath.FromSlash(to)))
}
```

### 5.2 HTTP: `net/http` behind `guard`

- **Server settings:** `ReadHeaderTimeout` 10 s, `IdleTimeout` 60 s, `MaxHeaderBytes` 8 KiB, and `http.MaxBytesReader` capping request bodies at 16 MiB. Each timeout gets an exact-time test in a bubble (§9).
- **Files:** `http.ServeContent` provides Range, `If-None-Match` and `If-Modified-Since`. The preview origin is `http.FileServerFS(root.FS())` wrapped in its security headers.
- **Saves:** `PUT /f/<path>` streams through `root.WriteFrom` with `If-Match` conflict detection (§5.3).

```go
// Wrap puts h behind three checks. Host must be the literal address sumi
// bound, which defeats DNS rebinding. The session cookie must match. Every
// method other than GET and HEAD must carry "X-Sumi: 1": no other origin can
// send that header without a CORS preflight, and sumi never answers one.
func Wrap(h http.Handler, addr, cookie, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookie)
		switch {
		case r.Host != addr,
			err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(token)) != 1,
			r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Sumi") != "1":
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}
```

### 5.3 UI (host-browser face)

- **Layout:** three panes (tree, editor, preview) plus a collapsible Network pane (§5.12), in a CSS grid with draggable splitters. The JS is plain, with no framework and no build step, kept under 600 lines.
- **Server-rendered parts:** directory listings, the Markdown page wrapper and error pages go through `html/template`, so escaping depends on context rather than on discipline.
- **Editor:** a `<textarea>` with a gutter and an overlay highlighter, off above 1 MiB. Keys: Ctrl-S saves, Ctrl-P quick-opens, Ctrl-Shift-F searches content. Go files are gofmt'd on save.
- **Save:** `If-Match: <size+mtime etag>`. A 412 shows a conflict bar: *changed on disk — reload · overwrite · diff*.
- **Large files:** above 4 MiB a file opens read-only and pages by line range. Binary files get a hex view of the first 64 KiB.
- **Startup:** sumi opens `http://127.0.0.1:P/?t=<crypto/rand.Text token>`. The server sets an HttpOnly, SameSite=Strict cookie `sumi_<P>`, then redirects with a 303 to `/` so the token leaves the address bar.
- **Search:** streaming grep by default. With the new budget there's room for an optional trigram index, capped at 8 MiB, for trees where grep is slow.

### 5.4 Preview origin

Unchanged from revision 1. A second listener on `:Q` serves the tree at `/`:

- **Rules:** GET and HEAD only; Host must be `127.0.0.1:Q`; `Cross-Origin-Resource-Policy: same-origin`; `frame-ancestors` limited to the UI; `nosniff`; `no-store`.
- **The iframe:** `allow-scripts allow-same-origin allow-forms allow-modals allow-popups`. The page keeps its own origin (`:Q`), so its fetches and ES module imports work. Requests it sends to the UI can't pass the `X-Sumi` rule.
- **Live reload:** the preview server records the set of paths each page loaded. A change to any of them reloads the iframe.
- **Markdown:** `?render` returns rendered HTML with scroll sync. The opt-in console bridge forwards `console.*` to the UI.
- **New in rev 2:** the recorded set of loaded paths is also the input for the page-load estimate (§5.12).

### 5.5 `md` · 5.6 `hl` · 5.7 `watch`

- **`md`:** a CommonMark subset plus GFM tables, task lists and strikethrough. Two passes: link definitions first, then block-by-block streaming. Measured against the CommonMark spec examples, and fuzzed.
- **`hl`:** `go/scanner` for Go, and one table-driven lexer for JS, CSS, HTML, JSON, shell, Python and C.
- **`watch`:** inotify on Linux; kqueue on macOS and BSD, watching a bounded set because each watch costs an fd; `ReadDirectoryChanges` on Windows; a 1 s stat poll on Plan 9 and as a fallback. Events pass through `hub.Coalesce` (50 ms), whose timing is tested exactly (§9).

### 5.8 `ctl`: commands are text

The Acme-style tag lines are unchanged: `Get`, `Put`, `Preview`, `Del`, `New`, `Look`, `Rename`, `Mem`, `Exit`, plus shell commands with `-exec`. Two new commands, `Sim` and `Tunnel`, open the Network pane. `sumi ctl` speaks plain text by default, and `-json` gives structured output for scripts that want it.

### 5.9 `tui`

Unchanged:
- raw mode through `syscall` on each OS (`/dev/consctl` on Plan 9);
- frames diffed against a back buffer;
- a piece table over an mmap'd original;
- Markdown and HTML previewed as ANSI text.

`sumi sim` and `sumi tunnel` already work from any terminal.

### 5.10 `budget`

```go
// Apply: two Ps, a soft heap ceiling, an eager GC. Env vars always win.
func Apply(limitMiB int64) {
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(2)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(limitMiB << 20)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
}
```

`cmd/sumi` calls `Apply(20)`. A 20 MiB soft heap limit plus the binary's touched code pages stays under the 32 MiB ceiling. Readers per OS:

| | Private RSS | Peak RSS | CPU time |
|---|---|---|---|
| Linux | `RssAnon` ✓ | `VmHWM` ✓ | `Getrusage` ✓ |
| macOS, BSD | `Getrusage` | `Getrusage` | `Getrusage` ✓ |
| Windows | `K32GetProcessMemoryInfo` | `PeakWorkingSetSize` | `GetProcessTimes` ✓ |
| Plan 9 | `/proc/$pid/segment` | — | `/proc/$pid/status` |

### 5.11 `glass` (P5, required: D1)

Same pipeline as revision 1: tokenizer → tree builder → CSS cascade → block and inline layout → paint into `image.RGBA` → fbdev, Plan 9 `/dev/draw`, X11 wire, Wayland `wl_shm`, or Windows GDI. There is still no JavaScript. The larger budget makes room for a self-written TrueType rasterizer (quadratic Béziers into an alpha mask, about 1,500 lines), so glass could use real fonts instead of bitmap ones.

### 5.12 Bubbles: `bubble`, `netsim`, `sim`, and `sumi tunnel` — new

#### What the 1.24 experiment provides

Go 1.24 shipped `testing/synctest` as an experiment enabled with `GOEXPERIMENT=synctest`, with an API that may change. Its two functions:
- **`Run(f)`** starts `f` in an isolated "bubble" of goroutines with a fake clock that starts at midnight UTC on 2000-01-01.
- **`Wait()`** blocks until every other goroutine in the bubble is durably blocked.

The clock moves only when every goroutine in the bubble is *durably blocked*. In 1.24 that means:
- a send or receive on a channel created in the bubble;
- a `select` over such channels;
- `sync.Cond.Wait`;
- `time.Sleep`.

A goroutine in a system call or waiting on network I/O is never durably blocked. Neither is `sync.Mutex`. `sync.WaitGroup.Wait` isn't on 1.24's list either, though the current synctest docs include it.

#### Verified here, on go1.24.13

| Question | Answer |
|---|---|
| Does `synctest.Run` work outside a test binary? | **Yes.** An ordinary `main` advanced 90 virtual minutes in 83 µs of real time. |
| Is a goroutine blocked on `net.Pipe` durably blocked? | **Yes.** `Wait` returned with the reader parked, so in-memory networks drive the clock. |
| Can a deadlocked bubble be survived? | **Yes.** `Run` panics in its caller, `recover` catches it, and the process keeps running. |
| Does a live `net/http` handler survive running a bubble? | **Yes.** A request to `/bubble` slept an hour of fake time and answered at once. |
| What does it cost in size? | **4 KiB** once `net/http` is linked. |
| Does the binary say it was built this way? | **Yes.** `go version` reports `go1.24.13 X:synctest`. |
| Does the experiment still exist in current Go? | **No.** go1.27.5 rejects `GOEXPERIMENT=synctest`; its synctest has only `Test`, `Wait` and `Sleep`. |
| Is there a way out once the cap moves past 1.25? | **Yes.** A `go test -c` binary using `synctest.Test` ran standalone on go1.27.5 (a 4.8 MB binary, 20 MiB simulated). |

#### `bubble`: the only import of `testing/synctest` in app code

```go
// Run executes f in a bubble. The clock starts at 2000-01-01 00:00 UTC and
// jumps forward whenever every goroutine in the bubble is durably blocked
// (channel operations, select, sync.Cond.Wait, time.Sleep). Run returns
// once every goroutine f started has exited. A deadlock comes back as an
// error instead of killing the process. A panic in any other goroutine of
// the bubble still crashes, so simulated goroutines must recover their own.
func Run(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("bubble: %v", r)
		}
	}()
	synctest.Run(f)
	return nil
}
```

Builds without the experiment compile `stub.go` instead. `sumi sim` then prints *built without GOEXPERIMENT=synctest* and exits 1, and everything else works.

#### `netsim`: one link model, two clocks

`netsim` is written only against package `time`. On the wall clock it really delays bytes. Inside a bubble the same code reads fake time, and an hour of transfer costs milliseconds.

```go
// Link is a full-duplex path. Every connection spliced through the same
// *Link shares its bottleneck, so concurrent transfers contend for the rate.
// A Link must not be copied after first use.
type Link struct {
	Latency    time.Duration // one-way propagation delay
	BitsPerSec int64         // bottleneck rate in each direction; 0 = unlimited
	Window     int           // unacknowledged bytes per connection and direction; 0 = 256 KiB

	Up, Down Meter // totals: dialer→listener and listener→dialer
	up, down wire
}
```

```go
// occupy reserves the wire for n bytes and returns once they are clocked out.
func (w *wire) occupy(n int, bps int64) {
	if bps <= 0 {
		return
	}
	d := time.Duration(int64(n) * 8 * int64(time.Second) / bps)
	w.mu.Lock()
	start := time.Now()
	if w.next.After(start) {
		start = w.next
	}
	w.next = start.Add(d)
	done := w.next
	w.mu.Unlock()
	time.Sleep(time.Until(done))
}
```

How a byte moves through a Link:
1. The sender waits for a window slot.
2. It occupies the shared wire for its serialization time.
3. It arrives `Latency` later.
4. Its acknowledgement frees the slot another `Latency` after that. So throughput is the smaller of the bottleneck rate and window ÷ RTT, and connections on one `*Link` share the bottleneck first come, first served.

Frame buffers are pooled. A 1 GiB simulation allocates 8 MiB.

| Scenario | Model | Result | Error |
|---|---:|---:|---:|
| 10 MiB, 10 Mbit/s, 50 ms one-way, 1 MiB window *(bubble)* | 8.4386 s | 8.4386 s | 0 |
| 10 MiB, 1 Gbit/s, 256 KiB window, 100 ms RTT *(bubble)* | 4.000 s | 3.957 s | −1.1% |
| 4 × 2.5 MiB sharing 10 Mbit/s, last finisher *(bubble)* | 8.4386 s | 8.4386 s | 0 |
| `net/http` GET of 10 MiB, 10 Mbit/s, 50 ms *(bubble, real HTTP stack)* | 8.4886 s | 8.4888 s | +0.002% (headers) |
| 256 KiB through a **real TCP tunnel**, 4 Mbit/s, 10 ms *(wall clock)* | 534 ms | 548 ms | +2.5% |

#### `sim`: estimates, with their cost

`sim.Transfer` runs the real `net/http` server and client over a `netsim.Listener` inside a bubble. Its report has two halves:
- **network time on the fake clock;**
- **what the estimate cost on the real machine:** CPU time from `getrusage`, bytes allocated, and peak RSS.

Compute takes zero time on the fake clock, so CPU is measured, not simulated. Actual output from the seed binary:

```
$ sumi sim -mbit 100 -latency 20ms -window 256 -clients 64 -mib 16
link      100 Mbit/s · 20ms one-way · window 256 KiB · 64 client(s) × 16 MiB
estimate  1m25.94s until the last client finished
clients   first 1m25.836s · median 1m25.899s · last 1m25.94s
moved     1024.0 MiB
cost      real 597ms · cpu 633ms · alloc 8.3 MiB · peak RSS 17.6 MiB

$ sumi sim -mbit 20 -latency 120ms -window 512 -clients 8 -mib 50
estimate  2m48.013s until the last client finished
cost      real 148ms · cpu 166ms · alloc 1.3 MiB · peak RSS 8.3 MiB
```

Every in-flight byte is real memory, so `sim` refuses any spec where clients × window could exceed 16 MiB (`sim.MaxInFlight`). That keeps the simulator inside the 32 MiB ceiling.

#### What gets built on top

| Feature | Phase | What it does |
|---|---|---|
| `sumi sim` | P0 ✓ | CLI estimate for N clients over a link profile |
| `sumi tunnel` | P0 ✓ | real TCP forwarder; the same Link shapes and meters live traffic; totals every 2 s |
| Network pane | P3 | the UI front end for sim and tunnel, with go-echarts charts of throughput over (virtual or real) time; meters stream over SSE |
| Page-load estimate | P3 | replays the preview's recorded set of loaded paths through the real preview handler, 6 connections per host like an HTTP/1.1 browser, over profiles such as "LAN", "4G" and "3G". It reports transfer time only: no JS execution and no parse order. |
| Estimate vs. measure | P3 | runs `sim` and then `tunnel` on the same spec, and shows both. The difference calibrates the model. |
| Miniature topologies | P4 | Links chained by splicing pipes (client → Wi-Fi → WAN → server); jitter and loss from a seeded `math/rand/v2` PCG, so every run with the same seed is identical |
| `sim.Cost(f)` | P4 | dry-runs any Go func that sleeps or uses timers (retry and backoff policies, sync schedules, rate limiters) and reports virtual duration, CPU and allocations. Example: how long does autosave's offline retry take to give up? |

#### Rules for code that runs inside a bubble

1. **In-memory connections only** (`netsim.Pipe`, `netsim.Listener`). A goroutine waiting on a real socket stops the fake clock. Disk reads return normally but take zero virtual time.
2. **Create channels, timers and goroutines inside the bubble.** Touching a bubbled channel from outside panics.
3. **Use channels, not `sync.WaitGroup`,** to wait for goroutines. WaitGroup doesn't count as durably blocking in 1.24. `netsim.Splice` follows this rule.
4. **`sync.Mutex` is fine for short critical sections only.** It never parks durably, so never sleep while holding one. `wire.occupy` releases its lock before sleeping.
5. **Recover inside every simulated goroutine.** `bubble.Run` turns a deadlock into an error, but a panic in any other goroutine still kills the process.
6. **CPU time is free on the fake clock.** Report it from `budget.CPU`, never from `time.Since`.

#### The experiment's lifespan

| Toolchain | `synctest.Run` in sumi | Route |
|---|---|---|
| **1.24.x (the cap)** | ✓ with `GOEXPERIMENT=synctest` | what this plan ships |
| 1.25.x | ✓ old API still present under the experiment | possible, if the cap moves one step |
| 1.26+ | ✗ experiment removed (announced in the 1.25 notes; 1.27.5 rejects it) | ship the simulator as `sumi-sim`, a `go test -c` binary built on `synctest.Test`, run with `-test.run=Sim`. It's still one binary, still offline (verified on 1.27.5). |

---

## 6. Security model

| Threat | Control | Test |
|---|---|---|
| A website reads or writes files through sumi | Host must equal the literal `127.0.0.1:P`; session cookie; `X-Sumi` on every write; preflights get a 403 | `guard.TestWrap` ✓ |
| Other users on the same machine | 128-bit token; discovery file mode 0600 | P1 |
| Escaping the tree | every file operation goes through `os.Root`; `Clean` rejects `\` | `root.TestEscapes` ✓, `FuzzClean` ✓ |
| A previewed page attacks the UI | separate origin; sandbox; `X-Sumi` rule | P2 browser test |
| Other sites embed or frame preview files | CORP same-origin; `frame-ancestors`; Host check | P2 |
| Slow or oversized requests | `ReadHeaderTimeout`, `MaxHeaderBytes`, `MaxBytesReader` | exact-time bubble tests, P1 |
| `sumi tunnel` turned into an open relay | listens on loopback by default; forwards only to its `-to` | P1 |
| A simulation touching the real network | `sim` dials only `netsim.Listener`. A real socket inside a bubble isn't durably blocked, so it would stall the fake clock and hang the run rather than fail it; sim never opens one | `sim` tests ✓ |
| Running an unsupported toolchain plus an experiment | 1.24 is past its support window, and `net/http` and `crypto/tls` are now linked (TLS is never served). Bubble code is reached only from `sim` and tests, and `SYNCTEST=0` builds a binary with no bubble code. | §11 |
| Exposure on the LAN | `serve` is read-only; binding beyond loopback needs an explicit `-addr` | P1 |

---

## 7. Phases

| Phase | Delivers | Exit criteria | Gates |
|---|---|---|---|
| **P0 Skeleton, gates, bubbles** — *done in the seed* | root, guard, budget, bubble, netsim, sim, `hub.Coalesce`, `sumi sim`, `sumi tunnel`, `sizegate`, `build.sh`, `toolchain.sh`, three workflows | tests pass plain and with `GOEXPERIMENT=synctest -race`; reproducible builds for 10 targets; every model check within 2.5% | 5.86 MiB ✓ |
| **P1 Workbench core** (1–2 wk) | net/http server with guard and timeouts; UI shell (tree, editor, etag saves, rename, trash); `mimetab`; `sumi serve`; cookie handshake; browser launch | edit and save in four browsers; server timeouts tested exactly in bubbles; `sumi serve .` serves a site | disk ≤ 16 MiB · idle RSS ≤ 12 MiB |
| **P2 Preview** (2 wk) | preview origin; split view; `md` with spec tests; `hl`; `watch` on three OS families; reload on any loaded file | Markdown edits show ≤ 100 ms after save on 2 cores; an ES-module page runs | peak RSS ≤ 24 MiB |
| **P3 Acme layer + Network pane** (2 wk) | tag lines, `ctl`, search, console bridge; Network pane with go-echarts; page-load estimate; estimate vs. measure | a page-load estimate within 10% of a shaped real load of the same files | |
| **P4 Terminal face + topologies** (2–3 wk) | TUI on four OS families; chained Links, seeded jitter and loss; `sim.Cost` | usable over ssh on a headless 2-core machine; same seed gives identical runs | |
| **P5 Glass** (2–4 mo, required by D1) | §5.11 | renders sumi's docs legibly on fbdev and X11 | `sumi-glass` ≤ 20 MiB |
| **P6 1.0** (days) | signed checksums, SBOM (`go version -m`), docs, budget dashboard | released | |

---

## 8. Build, CI, release

```bash
#!/usr/bin/env bash
# build.sh — every target, static, stripped, reproducible. Output: dist/
# Release builds carry GOEXPERIMENT=synctest (sumi sim); SYNCTEST=0 leaves it out.
set -euo pipefail
ver=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
tags=${TAGS:-}
exp=synctest; [[ ${SYNCTEST:-1} == 0 ]] && exp=
targets=${TARGETS:-"linux/amd64 linux/arm64 linux/riscv64 darwin/amd64 darwin/arm64
  windows/amd64 windows/arm64 freebsd/amd64 openbsd/amd64 plan9/amd64"}
case $(go env GOVERSION) in go1.24.*) ;; *) echo "build.sh: need go1.24.x, have $(go env GOVERSION)" >&2; exit 1;; esac
rm -rf dist && mkdir -p dist
for t in $targets; do
  os=${t%/*} arch=${t#*/} ext=
  [[ $os == windows ]] && ext=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOEXPERIMENT=$exp go build -trimpath -buildvcs=false -tags "$tags" \
    -ldflags "-s -w -buildid= -X main.version=$ver" \
    -o "dist/sumi-$os-$arch$ext" ./cmd/sumi
done
(cd dist && sha256sum sumi-* > SHA256SUMS)
```

```
push / PR ─► ci.yml: vet + test (plain) · vet + test -race (GOEXPERIMENT=synctest)
                     · fuzz 30 s/target · build.sh · sizegate (16 MiB) · RSS gate (P1)
                │ passes on main ─► record-budget.sh ─► budget-data branch (no recursion)
                │ a gate fails ─► repository_dispatch: budget-breach
                ▼
        budget-alert.yml: gh issue create --label budget
                └─► at depth 0 only: gh workflow run ci.yml -f profile=true -f depth=1
tag v* ─► release.yml: build · sizegate · rebuild and diff checksums · gh release create
```

GitHub doesn't start a new workflow run for events triggered with `GITHUB_TOKEN`, except `workflow_dispatch` and `repository_dispatch`. The alert loop uses exactly those two, and the `depth` counter stops the two workflows from re-dispatching each other forever. `budget-alert.yml` is unchanged from revision 1:

```yaml
name: budget-alert
on:
  repository_dispatch:
    types: [budget-breach]
permissions:
  contents: read
  issues: write
  actions: write                # gh workflow run
jobs:
  alert:
    runs-on: ubuntu-latest
    steps:
      - env:
          GH_TOKEN: ${{ github.token }}
          SHA: ${{ github.event.client_payload.sha }}      # via env, never inline: no script injection
          DEPTH: ${{ github.event.client_payload.depth }}
        run: |
          [[ $SHA =~ ^[0-9a-f]{40}$ && $DEPTH =~ ^[0-9]$ ]] || exit 1
          gh issue create -R "$GITHUB_REPOSITORY" --label budget \
            --title "budget breach at ${SHA:0:7}" \
            --body "sizegate failed on $SHA (depth $DEPTH)."
          if (( DEPTH < 1 )); then     # reciprocal: one profiling re-run, never a loop
            gh workflow run ci.yml -R "$GITHUB_REPOSITORY" --ref main -f profile=true -f depth=$((DEPTH + 1))
          fi
```

- **`setup-go`** is pinned to `1.24.13`, and `build.sh` refuses to run on any other minor version. Where the module proxy is unreachable, `scripts/toolchain.sh` builds 1.24.13 from GitHub's source release using any newer Go (2 m 16 s on 2 cores here).
- **go-echarts** enters go.mod in P3 as sumi's only dependency. `echarts.min.js` (Apache-2.0) is vendored with its NOTICE, and the chart page sets `AssetsHost: "/"` so it never reaches for a CDN. CI checks that `go version -m` on the binary lists exactly one dependency.
- **Not yet exercised end to end:** the workflows, `record-budget.sh` and the Terraform need a live repo.

---

## 9. Testing

- **Exact-time concurrency tests** (`//go:build goexperiment.synctest`, run in CI with `-race`). Because the clock is fake, assertions use `==`, not ranges, and an hour of waiting costs nothing. Planned targets:
  - `hub.Coalesce` (written, shown below);
  - server `ReadHeaderTimeout`: a slow client over a `netsim` pipe must be cut off at exactly 10 s;
  - `IdleTimeout`;
  - the SSE hub;
  - the poll watcher's 1 s tick;
  - autosave and offline retry;
  - `tunnel` shaping;
  - ctl command ordering.

```go
//go:build goexperiment.synctest

package hub

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// Timing is asserted exactly: on the fake clock nothing is flaky.
func TestCoalesce(t *testing.T) {
	synctest.Run(func() {
		in := make(chan string)
		out := Coalesce(in, 50*time.Millisecond)
		t0 := time.Now()
		in <- "a.md"
		time.Sleep(20 * time.Millisecond)
		in <- "style.css"
		in <- "a.md"
		synctest.Wait() // every goroutine is now parked: Coalesce must not have emitted yet
		select {
		case b := <-out:
			t.Fatalf("emitted early: %v", b)
		default:
		}
		got := <-out
		if el := time.Since(t0); el != 50*time.Millisecond {
			t.Fatalf("batch after %v, want exactly 50ms", el)
		}
		if !slices.Equal(got, []string{"a.md", "style.css"}) {
			t.Fatalf("batch %v", got)
		}
		time.Sleep(time.Hour) // an hour of quiet costs nothing
		in <- "b.md"
		close(in)
		if got := <-out; !slices.Equal(got, []string{"b.md"}) {
			t.Fatalf("second batch %v", got)
		}
		if _, ok := <-out; ok {
			t.Fatal("out not closed")
		}
	})
}
```

- **Model tests:** the five rows of §5.12's table, with tolerances of 1–5% (bubbles) and 10–50% (wall clock).
- **Unit and fuzz tests** for every package. `scripts/fuzz.sh` runs each target in turn.
- **Benchmarks** with `b.Loop` (new in 1.24).
- **Budget tests on Linux CI:** a scripted load of 200 mixed requests plus 8 × 100 MiB streams, failing on the RSS gates above; and an idle CPU delta of at most 1 tick over 10 s.
- **Browser smoke test** using only bash: `chromium --headless --dump-dom`. Each release also gets a manual checklist for Firefox, Safari and Edge.
- **Security tests:** a forged Host header, a write without `X-Sumi`, a symlink escape, and a non-GET request to the preview origin.

---

## 10. Dependency policy

- **The standard library, plus go-echarts from P3.** go-echarts' own go.mod requires testify for its tests. That puts testify in the module graph and go.sum, but not in the binary, which CI confirms with `go version -m`.
- **Still kept out:** `mime` (it reads the host's mime.types files); `text/template` for HTML (use `html/template`); and anything not on the allowed list.
- **`unsafe`** counts as part of the standard library (D5, 25 Dec 2026), except in the security-critical packages and untrusted-input parsers that CLAUDE.md rule 2 names, where it stays banned.
- **upspin:** allowed, but upspin.io requires x/crypto, x/net, x/text, protobuf, blackfriday, yaml.v2, fuse and gziphandler, none of which is on the allowed list. If Upspin trees are ever wanted, they belong in a separate `sumi-upspin` binary.

---

## 11. Risks and open questions

1. **The host browser is a runtime dependency in spirit.** The terminal face and glass mitigate it; whether that's acceptable is your call (§2).
2. **Go 1.24 no longer gets upstream fixes, and synctest now pins it.** Each major release is supported until two newer ones ship, so 1.26 (released 2026-02-10) ended 1.24's support. The last patch, 1.24.13, came out on 2026-02-04. Rev 2 links `net/http` and `crypto/tls`, so this exposure is larger than in rev 1. It is bounded by loopback-only serving, the Host check and strict timeouts.
3. **An experimental API in release builds.** Upstream has frozen it: it only exists in 1.24 and 1.25. Mitigations: only `bubble` imports it; `SYNCTEST=0` builds a version without it; the `go test -c` route covers later toolchains.
4. **Simulation fidelity.** The model is bottleneck + latency + window. It has no TCP slow start, congestion control or HTTP/2 yet, and loss and jitter come only in P4. Estimate-vs-measure (P3) exists to calibrate it, and every estimate is labeled as transfer time.
5. **Memory under simulation.** Bytes in flight are real memory. The 16 MiB in-flight cap and the 20 MiB soft heap limit keep sim inside the ceiling (measured peak: 17.6 MiB).
6. **The rename race on 1.24** is documented, and closes at 1.25.
7. **macOS kqueue needs one fd per watched node**, so sumi watches only a bounded set.
8. **Glass can grow without limit.** Keep it behind its build tag and keep JS out.
9. **"2 cores per type"** is my interpretation (§1); confirm it.

---

## Sources

- Go 1.24 release notes (os.Root, `testing/synctest` experiment) — https://go.dev/doc/go1.24
- `testing/synctest` at go1.24.13, package documentation — https://github.com/golang/go/blob/go1.24.13/src/testing/synctest/synctest.go
- Go blog, *Testing concurrent code with testing/synctest* — https://go.dev/blog/synctest
- Go 1.25 release notes (synctest GA, old API removed in 1.26; new Root methods; container-aware GOMAXPROCS) — https://go.dev/doc/go1.25
- Go release history and support policy — https://go.dev/doc/devel/release
- `os.Root` at go1.24.0 — https://pkg.go.dev/os@go1.24.0#Root
- GitHub Actions: triggering a workflow from a workflow — https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow
- go-echarts — https://github.com/go-echarts/go-echarts · offline assets — https://github.com/go-echarts/go-echarts-assets
- upspin go.mod — https://github.com/upspin/upspin/blob/master/go.mod
- Rob Pike, *Acme: A User Interface for Programmers* — https://9p.io/sys/doc/acme/acme.html
- Measurements: produced for this plan on go1.24.13 (built from source), linux/amd64, two cores; `exp/bench/run.sh` and the seed's tests reproduce them.
