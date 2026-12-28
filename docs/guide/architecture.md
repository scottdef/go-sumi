# Architecture

sumi is one Go process. `cmd/sumi` parses flags and dispatches; everything else is a small `internal/` package with one job. This page shows how the pieces connect. The design notes, with every decision and its reasons, are in [PLAN.md](https://github.com/scottdef/go-sumi/blob/main/docs/PLAN.md).

## The process

```text
                sumi: one process · GOMAXPROCS=2 · soft heap limit 20 MiB
 ┌───────────────────────────────────────────────────────────────────────────┐
 │ root (os.Root)                every byte into or out of the tree          │
 │ watch: inotify │ kqueue │ ReadDirectoryChangesW │ poll ──► hub ──► SSE    │
 │ md · hl · mimetab · search · ctl · charts (go-echarts)                    │
 │                                                                           │
 │ net/http + guard                                                          │
 │   ├─ :P  UI origin        read/write · Host + cookie + X-Sumi             │
 │   └─ :Q  preview origin   read-only GET/HEAD · the tree served at /       │
 │                                                                           │
 │ netsim: Link = latency + shared bottleneck + window (+ jitter, loss)      │
 │   ├─ on the wall clock:   sumi tunnel · Network pane tunnels (real TCP)   │
 │   └─ in a bubble:         sumi sim · page-load estimates · cost reports   │
 │                                                                           │
 │ tui (raw terminal, piece table)     glass (HTML/CSS subset → pixels)      │
 └───────────────────────────────────────────────────────────────────────────┘
            ▲ 127.0.0.1 only
  browser tab:  [ tree │ editor │ <iframe src="http://127.0.0.1:Q/…"> ]
```

The browser draws the workbench; sumi serves it. The tui and glass draw for themselves, and need no server at all: they read the tree through `root` directly.

## Packages

### Shared core

| Package | Job |
|---|---|
| `root` | Confines every file operation to the tree. Wraps Go 1.24's `os.Root` and adds what 1.24 lacks: `MkdirAll`, atomic streamed `WriteFrom`, `RemoveAll`, `Rename`, and a `Clean` that rejects backslashes. |
| `budget` | Pins the resource envelope (`GOMAXPROCS`, soft heap limit, `GOGC`) unless the environment overrides it, and reads RSS, peak RSS and CPU time on each OS. |
| `watch` | Reports changed paths: inotify, kqueue or `ReadDirectoryChangesW` where the OS has one, a stat poll elsewhere. |
| `hub` | Batches change events for 50 ms and fans them out to the UI over server-sent events. |
| `md` | Markdown to HTML as it reads: CommonMark plus GFM tables, task lists and strikethrough. |
| `hl` | Highlights source code: `go/scanner` for Go, one table-driven lexer for JS, CSS, HTML, JSON, shell, Python and C. |
| `mimetab` | Extensions to media types from a fixed table, so every host serves the same bytes with the same type. |
| `search` | Greps the tree as it walks it, one regexp per line, streamed, with memory bounded by one read buffer. |

### The workbench

| Package | Job |
|---|---|
| `workbench` | Wires root, session, guard, api, ui, the preview origin and the watcher into the two servers `sumi [dir]` runs. |
| `server` | The hardened `http.Server` and its loopback listener. |
| `session` | Turns the one-time launch token into an HttpOnly cookie and takes it out of the address bar. |
| `guard` | Admits only this browser tab talking to this process: exact Host, the cookie, and `X-Sumi` on every write. |
| `api` | The UI origin's file API: list, read, save, move, mkdir, trash, all through `root`. |
| `ui` | The workbench page, its script and its stylesheet, embedded. Plain JavaScript, no framework, no build step. |
| `preview` | The read-only second origin: the tree at `/`, locked down by headers, recording what each page loads. |
| `ctl` | The tag-line commands, sent as text lines to `POST /ctl` by the UI and by `sumi ctl`, plus instance discovery. |
| `launch` | Opens the URL in the host browser, as a convenience only: the URL is always printed. |
| `static` | `sumi serve`: a read-only web server for one tree. |

### The network lab

| Package | Job |
|---|---|
| `bubble` | The only importer of `testing/synctest`. Runs code on a bubble's fake clock, and turns a deadlock into an error. Without the experiment it is a stub that says so. |
| `netsim` | Shapes byte streams: one-way latency, a shared bottleneck rate, a per-connection window, optional jitter and loss, and chained hops. In-memory pipes and listeners for bubbles; a TCP forwarder for tunnels. |
| `sim` | Runs the real `net/http` server and client over a `netsim` link inside a bubble, and reports the estimate and its cost. |
| `netpane` | The Network pane's server side: sim and tunnel results as pages on the UI origin, page-load estimates, estimate vs. measure. |
| `charts` | Draws charts with go-echarts from the embedded `echarts.min.js`, under a content security policy that admits only the chart's own script. |

### The terminal face

| Package | Job |
|---|---|
| `tui` | The file tree, an editor over a piece table, and Markdown and HTML previews drawn as text. Frames are diffed against a back buffer, so only changed cells are sent. |
| `piece` | The editor buffer: a piece table over the original file, which is memory-mapped rather than loaded. |
| `term` | Raw mode through system calls on each OS (`/dev/consctl` on Plan 9), always restored: on return, on panic, and on a signal. |
| `autosave` | Saves after a pause in typing, and retries with backoff while saves fail. |

### Glass

Glass is compiled in only with `-tags glass`, which makes the `sumi-glass` binaries.

```text
 bytes ─► html (tokenizer, tree builder) ─► css (cascade) ─► layout (block and inline)
       ─► paint (image.RGBA strips, font: TrueType rasterizer) ─► screen backend
            wayland (wl_shm) │ x11 (core protocol) │ fb (/dev/fbN) │ devdraw (rio) │ gdi │ headless
```

Each backend speaks its display's protocol itself: there is no libX11, no libwayland and no cgo. `paint` keeps one strip of the screen in memory at a time, never a whole frame. `viewer` ties it together: it loads documents through `root`, follows links that stay inside the tree, keeps history, and reloads when the page or its stylesheet changes.

## A request, end to end

Saving `notes/today.md` from the editor:

1. The editor sends `PUT /f/notes/today.md` to the UI origin, with the session cookie, `X-Sumi: 1`, and `If-Match` naming the version it opened.
2. `guard` checks that `Host` is exactly `127.0.0.1:P`, that the cookie matches (in constant time), and that a write carries `X-Sumi`. Anything else is a 403.
3. `server` has already capped the request line and headers at 8 KiB, with a 10 s header timeout, and `api` caps a save's body at 16 MiB.
4. `api` compares `If-Match` with the file's current size and modification time. A mismatch is a 412, which the UI shows as a conflict bar.
5. `root.WriteFrom` streams the body into `notes/.today.md.sumi~` through the `os.Root`, fsyncs it, and renames it over the target. Go files are gofmt'd first.
6. `watch` sees the change; `hub` batches it with anything else in the next 50 ms and pushes it to the browser.
7. The preview frame's page had loaded `notes/today.md`, so it reloads from the preview origin, which serves it read-only.

## Security model

| Threat | Control |
|---|---|
| A website reads or writes files through sumi | Host must equal the literal `127.0.0.1:P`; the session cookie; `X-Sumi` on every write; preflights get a 403 |
| Other users on the same machine | 128-bit token; the discovery file is mode 0600 in a 0700 folder |
| Escaping the tree | every file operation goes through `os.Root`; `Clean` rejects `\` |
| A previewed page attacks the UI | separate origin; sandboxed iframe; the `X-Sumi` rule |
| Other sites embed or frame preview files | `Cross-Origin-Resource-Policy: same-origin`; `frame-ancestors` limited to the UI; Host check |
| Slow or oversized requests | `ReadHeaderTimeout` 10 s, `IdleTimeout` 60 s, 8 KiB of headers, 16 MiB per save |
| `sumi tunnel` used as an open relay | listens on loopback by default; forwards only to its one `-to` |
| A simulation touching the real network | `sim` dials only in-memory listeners; a real socket can't make progress in a bubble |
| Exposure on the LAN | `serve` is read-only, and binding beyond loopback needs an explicit `-addr` |

Inside sumi's own code, the packages whose main job is security (`root`, `guard`, `session`, `server`, `static`, `preview`, `api`, `ui`, `workbench`, `ctl`, `launch`, `mimetab`, `search`) and every parser of untrusted bytes may not import `unsafe`. `scripts/verify.sh` enforces that list.

## Build, CI and release

```text
push / PR ─► ci.yml:  vet + test (plain) · vet + test -race (GOEXPERIMENT=synctest)
                      · fuzz 30 s per target · build.sh · size gate · RSS and CPU gates
              │ green on main ─► record-budget.sh ─► budget-data branch (history.csv)
              │ a gate fails  ─► repository_dispatch: budget-breach
              ▼
       budget-alert.yml: opens an issue labelled "budget", re-runs CI once with profiling
tag v* ─► release.yml: build · size gate · rebuild and compare checksums
                       · SBOM per binary · signed SHA256SUMS · GitHub release
```

- **Toolchain.** Go 1.24.13 exactly, with `GOTOOLCHAIN=local`. `build.sh` refuses any other minor version.
- **Reproducible.** `CGO_ENABLED=0 -trimpath -buildvcs=false -ldflags='-s -w -buildid='`. The release workflow builds twice and compares checksums.
- **Dependencies.** The standard library plus `go-echarts`. CI checks with `go version -m` that no other module is linked in.
- **Signing.** Ed25519 in signify's format, by the repository's own `tools/sign`. The public key lives in `keys/sumi.pub`.
- **Budgets.** `budget.txt` holds the size gates; `scripts/rssgate.sh` drives a scripted load and fails on the memory and CPU gates. Each green run on main appends its numbers to the `budget-data` branch, where `index.html` charts the history.

## Repository layout

```text
go-sumi/
├── cmd/sumi/             flags and dispatch only
├── internal/             one small package per job (above)
├── tools/                sizegate · sbom · sign · dashboard
├── scripts/              verify · build · release · toolchain · fuzz · rssgate · …
├── exp/bench/            its own module: re-measures what Go features cost
├── testdata/site/        the ES-module demo site used by tests
├── keys/sumi.pub         the release signing key
├── infra/github.tf       the repository, its label and branch protection
├── budget.txt            size gates per target
└── docs/                 this site, the manual, the plan, the task log
```
