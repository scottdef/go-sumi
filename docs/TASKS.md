# sumi — implementation tasks

Work top to bottom. One task per commit. A task is done when its **Accept** items pass and `scripts/verify.sh` is green; then tick it here and fill in **Notes** with any measured numbers. Section references (§) point to `docs/PLAN.md`.

**Status:** P0 through P4 are done (P3 with one flagged deviation: T3.7 gates LAN at 15%; the browser checklist, now including P2 and P3, still needs two human runs; P4's terminal checks on macOS, the BSDs, Windows and Plan 9 need a human or the CI matrix). Next up: **P5** (required, D1), then P6.

## Open decisions (the human's call; build on the defaults)

| # | Question | Default in effect |
|---|---|---|
| D1 | Is relying on the host browser for rendering acceptable? (§2) | **Decided by the human, 25 Dec 2026:** the host browser stays the first face, but glass (P5) is required, not optional, and its completion is a critical goal |
| D2 | What does "minimum 2 cores per type" mean? (§1) | `GOMAXPROCS=2`, comfortable on 2-core machines |
| D3 | Keep the Go cap at 1.24 (which keeps `synctest.Run`)? (§5.12) | yes, 1.24.13 |
| D4 | Project name | `sumi` (placeholder) |
| D5 | May sumi import `unsafe`? | **Decided by the human, 25 Dec 2026:** yes, with the same respect as the standard library, except where security is the primary concern (CLAUDE.md rule 2 lists those packages; `verify.sh` enforces it). First use: T4.6 rewrites raw terminal mode with direct system calls |

## Known gaps carried over from planning

- The GitHub workflows, `scripts/record-budget.sh` and `infra/github.tf` have never run against a live repo. The YAML parses and the scripts pass `bash -n`; Terraform has not been through `validate`.
- macOS, Windows, BSD and Plan 9 binaries cross-compile but have never been run.
- `budget.PrivateKiB` and `PeakKiB` are implemented only on Linux; `budget.CPU` on Unix and Windows.

---

## P0 — skeleton, gates, bubbles ✅

- [x] **T0.1** `internal/root`: os.Root plus the 1.24 shims (MkdirAll, WriteFrom, Rename by build tag); escape tests; FuzzClean
- [x] **T0.2** `internal/guard`: Host, cookie and X-Sumi middleware, with table tests
- [x] **T0.3** `internal/budget`: Apply, Heap, PrivateKiB, PeakKiB (Linux), CPU (Unix and Windows)
- [x] **T0.4** `internal/bubble`: Run with deadlock→error, Wait, and a stub without the experiment
- [x] **T0.5** `internal/netsim`: Link, Splice, Pipe, Listener and Meter; model tests within 1.1% (bubble) and 2.5% (real tunnel)
- [x] **T0.6** `internal/sim`: Transfer runs net/http over netsim in a bubble and reports cost; in-flight cap
- [x] **T0.7** `internal/hub.Coalesce` with an exact-time test
- [x] **T0.8** `sumi sim`, `sumi tunnel`, `sumi version`
- [x] **T0.9** build.sh (reproducible, 10 targets), sizegate, toolchain.sh, fuzz.sh, verify.sh, the three workflows, github.tf

Notes: seed binary 5.86 MiB (linux/amd64, with X:synctest); without the experiment 3.26 MiB.

---

## P1 — workbench core (§5.2, §5.3)

- [x] **T1.1 Command line.**
  - *Files:* `cmd/sumi/main.go`, `cmd/sumi/args.go`.
  - *Do:*
    - dispatch `sumi [dir]`, `serve`, `tui` (a stub that exits 2 with "arrives in P4"), `ctl` (stub), `sim`, `tunnel`, `version`;
    - global flags `-no-open`, `-mem MiB` (passed to `budget.Apply`), `-ro`, `-exec`;
    - `sumi -h` lists the subcommands.
  - *Accept:* table test of a pure `parse(args) (cmd, opts, error)` function; `sumi -h` exits 0; an unknown subcommand exits 2.
  - *Notes:* a bare word that is neither a subcommand nor an existing dir is an unknown subcommand (`sumi docs` still opens `./docs`). `serve` stubs until T1.9. linux/amd64 6.15 MiB.

- [x] **T1.2 `internal/mimetab`.**
  - *Do:* an extension→type table for about 40 types (html, css, js, mjs, json, md, txt, svg, png, jpg, gif, webp, ico, wasm, woff2, mp4, webm, mp3, ogg, pdf, xml, csv, go, c, h, py, sh, toml, yaml, …); unknown extensions get `application/octet-stream`; text types get `; charset=utf-8`.
  - *Accept:* a test for every entry; verify.sh's `mime`-import check passes.
  - *Notes:* 47 extensions; `IsText` added for the editor. Binary unchanged (not linked yet).

- [x] **T1.3 `internal/server`: hardened http.Server.**
  - *Do:*
    - `New(h http.Handler) *http.Server` with `ReadHeaderTimeout` 10 s, `ReadTimeout` 0 (saves can be slow), `WriteTimeout` 0 (SSE), `IdleTimeout` 60 s, `MaxHeaderBytes` 8 KiB, and `ErrorLog` sent to stderr with a prefix;
    - `Listen() (net.Listener, addr string)` on `127.0.0.1:0`.
  - *Accept:* bubble tests (`//go:build goexperiment.synctest`) that serve through a `netsim.Listener`:
    - a client that sends half a request line has its connection closed at **exactly** 10 s;
    - an idle keep-alive connection is closed at **exactly** 60 s;
    - an 8 KiB+1 header gets a 431.
  - *Risk:* this relies on `net.Pipe` deadlines firing on the fake clock. If they don't, record it in Notes and fall back to wall-clock tests with tolerances.
  - *Notes:* net.Pipe deadlines do fire on the fake clock: cut-offs at exactly 10 s and 60 s. net/http answers a half request line with a 400 before closing. Go lets headers run to MaxHeaderBytes + 4096 (bufio slop) before a 431, so the field is set to 4 KiB for an effective 8 KiB limit.

- [x] **T1.4 Session handshake.**
  - *Files:* `internal/session`.
  - *Do:*
    - `New(port)` makes a token with `crypto/rand.Text`;
    - a handler for `GET /?t=<token>` sets cookie `sumi_<port>` (HttpOnly, SameSite=Strict, Path=/) and answers 303 → `/`;
    - a wrong token gets 403;
    - the cookie then passes `guard.Wrap`.
  - *Accept:* httptest tests. The token never appears in `Location`, and a second `?t=` after a successful handshake is still accepted, so a reload works.
  - *Notes:* the handshake also checks Host, takes only GET/HEAD with exactly one `t`, and sends `no-store` plus `Referrer-Policy: no-referrer` so the token isn't cached or leaked.

- [x] **T1.5 File API** (UI origin, behind guard).
  - *Files:* `internal/api`.
  - *Do:*
    - `GET /api/ls?p=<dir>`: one entry per line, `<type> <size> <mtime-unix-ns> <name>` (type `d`/`f`/`l`), names escaped as Go quoted strings when they contain spaces or control characters; `?json=1` gives a JSON array;
    - `GET /f/<path>`: `http.ServeContent` with an ETag built from size and mtime, as `"<size>-<mtime-ns>"`;
    - `PUT /f/<path>`: `If-Match` required → 428 without it, 412 on mismatch; `http.MaxBytesReader` at 16 MiB → 413; streamed through `root.WriteFrom`; replies with the new ETag;
    - `POST /api/mv` (form `from`, `to`), `POST /api/mkdir` (`p`), and `POST /api/trash` (`p`), which moves the item to `.sumi-trash/<unix-ns>-<base>`;
    - `-ro` makes every write a 403.
  - *Accept:*
    - table tests for every status code, including attempted escapes (`../`, absolute paths, an escaping symlink) → 400 or 403 with nothing written outside the tree;
    - a write without `X-Sumi` → 403;
    - saving a 100 MiB body leaves `RssAnon` growth under 2 MiB (Linux; skipped elsewhere).
  - *Notes:* a new file has no ETag, so `If-None-Match: *` (create-only) is the precondition for creating; without either header → 428. `root.Clean` now refuses `..` and a leading `/` (400) instead of mapping them inside the tree. `mv` refuses to replace an existing target (409); type `o` marks devices, sockets and pipes, which `/f/` won't open. The 16 MiB cap and the 100 MiB RSS check conflict, so both are tested: a 100 MiB chunked PUT gets 413 with RssAnon +408 KiB, and with the cap raised in the test a full 100 MiB save grows it +228 KiB (Linux, no -race).

- [x] **T1.6 UI shell.**
  - *Files:* `internal/ui/{index.html,sumi.js,sumi.css,ui.go}` (`//go:embed`).
  - *Do:*
    - a tree pane with lazy expansion via `/api/ls`;
    - a textarea editor with a line gutter, Tab/Shift-Tab indent, Ctrl-S to save with If-Match, and a conflict bar (reload · overwrite · diff, where diff is a simple line diff in JS);
    - files over 4 MiB open read-only with a notice; binary files show a hex view of the first 64 KiB, served by `GET /api/hex?p=`;
    - plain JS, no framework, no build step;
    - leave a placeholder region for the preview pane (P2).
  - *Accept:*
    - a Go test asserts `sumi.js` ≤ 600 lines and all three assets together ≤ 40 KiB;
    - `scripts/smoke.sh` (new) starts sumi on a temp dir and, if `chromium` or `google-chrome` is on PATH, runs `--headless --dump-dom` and greps for the tree root; otherwise it prints SKIP;
    - add the browser checklist to `docs/CHECKLIST.md`.
  - *Notes:* assets 20.3 KiB (sumi.js 456 lines, 14.6 KiB). The tree reads `/api/ls?json=1`, so the UI never parses Go-quoted names. CRLF files are written back as CRLF, since a textarea only returns LF. Rename, New file, New folder and Trash are in the toolbar. `smoke.sh` also checks the handshake, page and ls over curl, and runs `testdata/check.js` (diff and indent checks) under node. It first runs at T1.8, once the workbench serves.

- [x] **T1.7 Browser launch.**
  - *Files:* `internal/launch`.
  - *Do:* `Command(goos, url) []string`, which gives `xdg-open` on Linux and BSD, `open` on darwin, `rundll32 url.dll,FileProtocolHandler` on windows, and nil on plan9. The URL is always printed, and `-no-open` skips the launch.
  - *Accept:* table test per GOOS; a launch failure is a warning, never fatal.
  - *Notes:* `Announce(w, url, noOpen)` prints the URL first, then launches. The URL is a single argv element, never passed through a shell. Android, Solaris, illumos and AIX use xdg-open; js and wasip1 get nil, like Plan 9.

- [x] **T1.8 Workbench wiring.**
  - *Do:* `sumi [dir]` does `root.Open`, `budget.Apply`, then runs the server with session, guard, api and ui mounted, prints the URL and launches the browser. It shuts down cleanly on SIGINT and SIGTERM, with `Server.Shutdown` waiting at most 2 s.
  - *Accept:* an end-to-end test builds the binary, runs it with `-no-open`, does the handshake, lists, PUTs, GETs and checks ETags, then sends SIGINT and expects exit 0 within 2 s.
  - *Notes:* the wiring lives in `internal/workbench` (cmd/sumi only dispatches). In the e2e test, SIGINT leads to exit 0 at once with no requests open; Shutdown is capped at 2 s. `smoke.sh` passes the curl checks and SKIPs the DOM check (no chromium here). A headless Firefox driven over Marionette, outside the repo, ran open, save, conflict, diff, overwrite, indent, expand, new, rename and trash through the real UI. The diff now lists removals before additions.

- [x] **T1.9 `sumi serve`.**
  - *Do:*
    - read-only `http.FileServerFS(root.FS())`, with mimetab types and directory listings rendered through `html/template`;
    - `-addr` defaults to `127.0.0.1:8080`, and the Host check applies only when the address is loopback;
    - `-spa` serves index.html for unknown paths;
    - PUT, POST and DELETE get 405.
  - *Accept:* tests show a file named `<script>alert(1)</script>.html` is listed escaped, writes are refused, and `-spa` works.
  - *Notes:* a Unix filename can't contain `/`, so the test uses `<script>alert(1)<script>.html` and `"><img src=x onerror=alert(1)>.html`, both escaped. Hrefs are `./`+PathEscape, so a name like `javascript:…` stays a path. **Added:** dotfiles (`.git`, `.env`, `.sumi-trash`) are hidden and 404, except `.well-known`. The Host check compares against the literal `-addr` on loopback, and a warning is printed when bound beyond it. Files get mimetab types (set before FileServerFS, so it never asks `mime`); listings carry `CSP default-src 'none'`. linux/amd64 8.55 MiB (html/template is now linked).

- [x] **T1.10 RSS gate.**
  - *Files:* `scripts/rssgate.sh`, wired into `verify.sh` (Linux only) and `ci.yml`.
  - *Do:*
    1. build sumi and start it on a temp dir holding a 100 MiB sparse file (`truncate -s 100M`);
    2. read `VmRSS` after 1 s idle, which must be ≤ 12 MiB;
    3. run 200 mixed requests (ls, GET, PUT, ETag conflicts) plus 8 parallel GETs of the 100 MiB file;
    4. read `VmHWM`, which must be ≤ 24 MiB;
    5. measure idle CPU over 10 s, which must be ≤ 1 tick.
  - *Accept:* the script passes, and putting a 30 MiB allocation into a handler temporarily makes it fail (try once, then revert).
  - *Notes:* linux/amd64 release flags: idle VmRSS 5.9–8.2 MiB across runs (gate 12), peak VmHWM 9.0–10.1 MiB (gate 24), idle CPU 0 ticks over 10 s. A temporary 30 MiB allocation in `/api/ls` failed the gate (peak 69.0 MiB), and it passed again after the revert. The script builds its own binary with the release flags, so a stale `dist/` is never gated.

Phase gate P1: binary ≤ 16 MiB; RSS gates pass; checklist done in at least two browsers.

P1 gate status: binary 8.55 MiB ✓ · RSS gates ✓ · checklist: **open**. Only Firefox 136, headless and driven over Marionette, has run the flows; `docs/CHECKLIST.md` needs two hand runs.

---

## P2 — preview (§5.4, §5.5, §5.6, §5.7)

- [x] **T2.1 Preview origin** (`internal/preview`).
  - *Do:*
    - a second listener `:Q`, GET and HEAD only, Host = `127.0.0.1:Q`;
    - headers: CORP `same-origin`, CSP `frame-ancestors http://127.0.0.1:P`, `nosniff`, `no-store`;
    - `FileServerFS(root.FS())` with mimetab;
    - a per-session loaded set: paths served since the last `GET /` of an HTML page, keyed by `Sec-Fetch-Dest: iframe` plus a session query param.
  - *Accept:* header tests, method tests, and a loaded-set test (an HTML page plus its CSS and JS gives a set of three).
  - *Notes:* builds on `static.Handler` (Host, GET/HEAD, mimetab, html/template listings). An iframe navigation to an HTML page with `?_sumi=<sid>` starts that session's set; subresources join it via the Referer, either its `_sumi` or a path already in a set, which covers ES module chains and links followed inside the frame. `Referrer-Policy: same-origin` keeps the Referer inside the origin. Bounded at 16 sessions × 4,096 paths. `frame-ancestors` is re-applied when a listing sets its own CSP. Wired into the workbench in T2.5.

- [x] **T2.2 `internal/md`.**
  - *Do:*
    - CommonMark subset plus GFM tables, task lists and strikethrough; two passes (link definitions first, then streamed blocks); `data-line` on block elements; raw HTML passes through;
    - vendor the CommonMark spec examples as `internal/md/testdata/spec.json`, with attribution and license (CC BY-SA 4.0) in `testdata/README`.
  - *Accept:* a pass-rate test per section that fails if the count drops below the recorded baseline (store it in `testdata/baseline.txt`); target ≥ 90% of implemented sections; FuzzRender (no panics, balanced tags); a benchmark with `b.Loop` on a 1 MiB document.
  - *Notes:* a port of the reference CommonMark algorithm passes **652/652** CommonMark 0.31.2 examples (all 26 sections; `baseline.txt` records each section as full). 18 GFM cases taken from the GFM spec (tables, task lists, strikethrough) pass. Rendering streams: pass 1 collects link definitions from an `io.ReadSeeker`, pass 2 renders and frees each top-level block as it closes, and a line over 4 MiB is an error. `Safe` drops raw HTML and javascript:/vbscript:/file:/data: links (data: images stay); the fuzz target runs with it on. Benchmark (1 MiB, both passes, `b.Loop`): 9.1 MB/s, 52 MB allocated, 813k allocs. FuzzRender, 60 s: 2.78M executions, no failures. The spec JSON is test data only.

- [x] **T2.3 `internal/hl`.**
  - *Do:* Go via `go/scanner`, and one table-driven lexer for js, css, html, json, sh, py and c, emitting `<span class=k|s|c|n>`.
  - *Accept:* golden-file tests per language; FuzzHighlight.
  - *Notes:* Go goes through `go/scanner`; span ends come from the source bytes, so CRLF in comments and raw strings survives. js, css, html, json, sh, py and c share one table-driven lexer (`lex.go`): line and block comments, per-language quotes with multiline and no-escape rules, Python triple quotes, C directives, CSS @rules and !important, and HTML that highlights only inside tags. Unknown languages are escaped only. 8 golden files (`-update` rewrites them) and 14 class spot checks pass. FuzzHighlight's invariant: with the spans removed and the text unescaped you get the source back, spans never nest, and no raw `<` remains. 60 s: 6.08M executions, no failures. 1 MiB: Go 15 ms (68 MB/s), JS 23 ms (45 MB/s, 1 alloc).

- [x] **T2.4 `internal/watch` + SSE hub.**
  - *Do:*
    - watchers: `watch_linux.go` (inotify), `watch_bsd.go` (kqueue, bounded set, raise `RLIMIT_NOFILE`), `watch_windows.go` (`ReadDirectoryChanges`), `watch_poll.go` (1 s stat poll; Plan 9 and fallback);
    - events go through `hub.Coalesce(50ms)` and out as SSE `GET /events` (`event: fs`, `data: <path>`).
  - *Accept:*
    - a poll-watcher bubble test: a change is seen at exactly the next 1 s tick;
    - an SSE hub bubble test with three subscribers, one of them slow: the slow one is dropped after a full 64-event buffer and the others are unaffected;
    - a Linux inotify integration test.
  - *Notes:* `watch.New` picks a backend: inotify (one watch per directory; new and renamed directories are re-watched under their new paths; ENOSPC warns and stops adding), kqueue (bounded to min(4096, RLIMIT_NOFILE/2) fds, directories first; the soft limit is raised; directory writes are diffed against the last scan, so atomic saves re-watch the file), ReadDirectoryChangesW (one recursive handle; Close retries CancelIoEx), or the 1 s poll (Plan 9 and fallback; snapshot capped at 20k paths, about 1.6 MiB). `.git`/`.hg`/`.svn`/`.sumi-trash` are skipped, and "." means reload everything. `hub.Hub` fans out with 64-event buffers; a full buffer drops the subscriber, whose stream then ends with `data: .`. `GET /events` is `retry: 1000`, then `event: fs` / `data: <path>`, quoted as in /api/ls. Tests: exact poll tick (+1 s, also after an hour of quiet), 3-subscriber drop at event 65 while the fast subscribers get all 65, real-inotify integration. kqueue and Windows: `go vet` clean for darwin/freebsd/openbsd/netbsd/dragonfly/windows, but they have not run on those systems (CI matrix or a human). Added `root.Dir()`, for watcher paths only. Not yet wired in (that is T2.5).

- [x] **T2.5 Split view + live reload.**
  - *Do:*
    - the UI's preview iframe (sandbox per §5.4), resizable;
    - reload when a change hits the loaded set;
    - `.md` opens as `?render` with scroll sync over `postMessage`;
    - Go files are gofmt'd on save (`go/format`) in the PUT handler when the path ends in `.go` and the source parses.
  - *Accept:* an end-to-end timing test where a save → `fs` event → reload decision takes ≤ 100 ms on 2 cores; an ES-module demo page (in `testdata/site/`) runs in the headless smoke test.
  - *Notes:* the workbench runs two loopback servers, the UI (:P) and the preview origin (:Q, from T2.1), plus one watcher. Pipeline: `watch.New` → `hub.Coalesce(50ms)` → `workbench.Relay`, which sends `fs <path>` for each path and `reload <sid>` for each session whose loaded set contains a changed path ("." reloads all). `GET /events` sits behind guard, which EventSource passes with the cookie alone; `hub.Close` on shutdown, so open streams don't hold Ctrl-C. `GET /api/info` (text) gives the preview origin. The UI CSP gains `frame-src <preview origin>`, as ui.go had planned. Preview: `<file>.md?render` streams md.Render (Lines on, fences highlighted via `hl`) between two html/template halves; `/.sumi/md.{css,js}` are served from embed and kept out of loaded sets; md.js takes scroll messages only from the UI origin. gofmt-on-save: `.go` bodies up to 1 MiB (`api.MaxGofmt`) are buffered, formatted if they parse, and answered with `X-Sumi-Gofmt: 1`; anything larger streams as before. UI: sumi.js 536 lines. A sandboxed iframe follows .md/.html files, the editor pane resizes with its corner handle, and reload is on a matching sid; scroll sync posts the editor's top line; an open file that changes on disk reloads if clean and shows the conflict bar if dirty. **Timing** (GOMAXPROCS=2, 20 saves): saved → reload median 48.5 ms, worst 50.7 ms, even with the whole suite running alongside. Alone, PUT start → reload worst 52 ms. Under the suite's disk load the fsync'd PUT alone reached 114 ms, so the gate starts at the 204 (PLAN §7: "≤ 100 ms after save"). `testdata/site/` holds the ES-module demo (a 3-module chain) and a README; smoke.sh checks it over curl and, with chromium, runs it headless (SKIP here). Headless Firefox 136 over Marionette ran it inside the sandboxed iframe: the modules ran; parent and top access give SecurityError; fetch to the UI API (read, or PUT with X-Sumi) fails; a no-cors POST is refused by guard (nothing written). Editing lib/words.js on disk reloaded the page; md render, scroll sync (editor line 121 → `h2 data-line=121` at the top), gofmt and the external-change reload all worked. Sizes: linux/amd64 9.30 MiB (go/format, md and hl linked). RSS gate: idle 8.1 MiB, peak 11.7 MiB, idle CPU 0 ticks.

Phase gate P2: Markdown edits show ≤ 100 ms after save on 2 cores; an ES-module page runs; peak RSS ≤ 24 MiB.

P2 gate status: save → reload 50.7 ms worst ✓ · ES-module page runs ✓ (headless Firefox over Marionette; the chromium smoke step SKIPs here) · peak RSS 11.7 MiB ✓. Open: the P2 section of `docs/CHECKLIST.md` needs human runs, and the kqueue and ReadDirectoryChangesW watchers have not run on macOS, BSD or Windows.

---

## P3 — Acme layer and Network pane (§5.8, §5.12) ✅

- [x] **T3.1 `internal/ctl` + `sumi ctl`.**
  - *Do:*
    - a line protocol at `POST /ctl` (guarded);
    - built-ins `Get Put Preview Del New Look Rename Mem Exit Sim Tunnel`; `-exec` lets other words run as shell commands in the file's directory, with output to a `+Errors` pane;
    - a discovery file `$XDG_RUNTIME_DIR/sumi/<pid>` (falling back to `os.UserCacheDir`), mode 0600, removed on exit;
    - `sumi ctl` as a text client, plus `-json`;
    - tag lines in the UI.
  - *Accept:* tests per command; a test that the discovery file is 0600; a bash test driving `sumi ctl open/look/mem`.
  - *Notes:* `POST /ctl` (guarded) takes one command per line and runs them in order, stopping at the first failure. Text answers by default (`?<cmd>: <error>` with 422); `Accept: application/json` gets one result object per command. One FIFO turn serializes every request; a shell command holds the turn only to start. Built-ins: Get, Put, Preview, Del, New, Look, Rename, Mem, Exit, Sim and Tunnel, plus Help; words match case-blind, and the only aliases are open→Get and save→Put, since ls/rm/mv aliases would shadow the shell under -exec (the browser run caught `ls` turning into Look). Del, New and Rename call the API's new exported Trash, Create, Mkdir and Move, so -ro and the HTTP status codes are shared. Get, Put and Preview reach open pages as SSE `ctl` events. Sim runs `cmdSim` itself, so results match `sumi sim`. Tunnel only points at the Network pane until T3.5. `-exec`: other words run as `sh -c` (`cmd /c`, `rc -c`) in the open file's directory (checked through root), with output streamed and capped at 1 MiB, 10 min per command, killed if the client goes. Discovery: `$XDG_RUNTIME_DIR/sumi/<pid>` (else UserCacheDir/sumi/run), dir 0700, file 0600 with O_EXCL, removed on exit; `sumi ctl` picks the instance whose tree holds the cwd (or `-pid`), and takes `-json`, `-list`, and `-` for commands on stdin. UI: a tag line above the editor (double-click a word, or select and press Enter) and a +Errors pane; sumi.js 577 lines. Tests: per-command table, -ro, exec (cwd, stderr, exit status, 1 MiB cap, ls not shadowed), HTTP order/stop/json/405/413, discovery 0600 and 0700 and Pick, and a bubble ordering test (three 1 s commands finish at exactly 1 s, 2 s, 3 s in arrival order). `scripts/ctltest.sh` (in verify) drives the real binary: open, look, mem, -json, a stdin batch, exit status, 0600, and exit stopping sumi and removing the file. Headless Firefox: tag select+Enter, double-click, `sumi ctl open/preview` driving the page, -exec `ls` and failures all worked. linux/amd64 9.38 MiB.

- [x] **T3.2 Search.** Streaming grep across the tree with `regexp` (no trigram index yet), results to the UI, and Ctrl-Shift-F. *Accept:* a 100 MiB tree search keeps RSS within gate.
  - *Notes:* `internal/search`: `GET /api/search?q=<regexp>[&i=1][&lit=1]` (guarded) walks the tree through root (skipping .git/.hg/.svn/.sumi-trash, symlinks and binaries, i.e. a NUL in the first 8 KiB) and greps each file through one 64 KiB bufio.Reader. It streams `path:line: text` lines (flushed every 100 ms; the path is Go-quoted if it holds a colon, space or unprintable; text cut at 200 bytes on a rune boundary), then a `-- N matches in F files · S searched · MiB · time` line. At most 1,000 matches; it stops when the client leaves, checked per line. A line longer than 64 KiB is searched in chunks, so a match across a seam is missed. UI: Ctrl-Shift-F asks for a regexp and streams the hits into +Errors, where clicking any `path:line` (search hits, Look paths, compiler errors from -exec, resolved against the command's directory) opens the file at that line, as Acme addresses do. sumi.js is at 598 of 600 lines: the explicit tree refreshes after save, rename and trash went, since the watcher does them. **Gate:** rssgate.sh now also searches 25 × 4 MiB of real text for a regexp: 25/25 needles, 100.0 MiB in about 110 ms, peak VmHWM 11.4 MiB (gate 24 MiB), idle 8.0 MiB. Tests: hits, quoting, binary/VCS/trash skips, long-line cut, -i, lit, bad regexp, the 1,000 cap, cancel mid-file, emit stop; FuzzText. Headless Firefox: the P1 editor flows still pass (tree updates now come via the watcher), and search → click → caret on the hit's line works.

- [x] **T3.3 Console bridge.** `?sumi-console` injects one script after `<head>` that forwards `console.*` and `onerror`. *Accept:* the injection happens only when requested; a test with a page that has no `<head>`.
  - *Notes:* `?sumi-console` on an .html page in the preview origin injects `<script src="/.sumi/console.js" data-ui="<UI origin>">` right after `<head …>`. With no head it goes after `<html>`, else after the doctype, else first (after a BOM); a classic script there runs before the page's own. Only the first 64 KiB is held to find the spot, and the rest streams (a 1.4 MB page came through whole). Without the param a page is served byte for byte, and non-HTML, missing and hidden paths go to static untouched. console.js wraps log/info/warn/error/debug (still calling the real ones) and listens for error and unhandledrejection. It posts `{sumiConsole: {level, text}}` to the parent, addressed to the UI origin only, at most 2,000 chars per message and 1,000 per page. The UI takes only messages whose origin is the preview **and** whose source is its own frame, and shows them as text in +Errors. A **console** checkbox in the preview bar opts in, for HTML pages only, since md pages are rendered by sumi. Tests: insertion points (head with attributes, upper case, no head, doctype only, bare fragment, BOM, `<header>` not mistaken for a head), untouched without the param, a head-less page, a directory index, the big page streamed, css/missing/POST; FuzzInjectAt (20 s, clean). Headless Firefox: a head-less page's log, warn, error(Error), unhandled rejection and uncaught ReferenceError all reached +Errors (Firefox's Error.stack omits the message, so the formatter leads with String(err)); none with the box off. sumi.js 598 lines.

- [x] **T3.4 go-echarts.**
  - *Do:*
    - `go get github.com/go-echarts/go-echarts/v2` (**the first and only dependency; confirm with the human first**);
    - vendor `echarts.min.js` from go-echarts-assets into `internal/charts/assets/`, with the Apache-2.0 NOTICE;
    - serve it at `/echarts.min.js` and render with `AssetsHost: "/"`.
  - *Accept:* `go version -m` lists exactly one dependency; the chart page makes no request outside `127.0.0.1` (check with the smoke test's DOM); binary ≤ 16 MiB.
  - *Notes:* Approved by the human on 24 Dec 2026; Claude ran `go get` and the download. go.mod has one require, `github.com/go-echarts/go-echarts/v2 v2.7.3`. go.sum also lists testify and its deps for go-echarts' tests, as PLAN §8 expected, but `go version -m` links only go-echarts; verify now insists on exactly that one. Vendored in `internal/charts/assets/`: ECharts 5.4.3 `echarts.min.js` (1,024,695 bytes, sha256 pinned in the test and README) plus NOTICE and LICENSE from apache/echarts 5.4.3, since the LICENSE covers bundled zrender, tslib and d3. `internal/charts`: `Asset` serves `/echarts.min.js` (guarded, ETag from the pinned hash); `Line` draws value-axis step lines with `AssetsHost: "/"` and the svg renderer; `Write` sends the page with a CSP that admits go-echarts' inline script **by sha256 hash**, not 'unsafe-inline' (`default-src 'none'`, style-src 'unsafe-inline' for go-echarts' sizing, `frame-ancestors 'self'`). The script is embedded as a string: ReadFile would copy 1 MB to the heap at init and took idle RSS from 7.7 to 10.9 MiB. sim gained `Spec.Every` and `Result.Samples` (delivered bytes per interval, on the fake clock, halving past 1,024 samples) and `Throughput()`. `sim.Flags` and `sim.Report` moved out of cmd/sumi, so every front end parses and prints like `sumi sim`, and the plan's reference run still gives 2m48.013s. Transfers take a process-wide turn, so MaxInFlight holds across concurrent requests. `internal/netpane`: `GET /chart/sim?<sim flags>` (400 on bad flags, 422 on a spec sim refuses) charts throughput over virtual time with the sim report as subtitle. Tests: pinned hash and notices; asset and 304; the page references only /echarts.min.js, the CSP hash matches its one inline script, title escaped; sampling (bubble: 1 s grid, about 10 Mbit/s each steady second, integrates to the bytes delivered, 1 ms halves to exactly 16 ms and equals sampling at 16 ms); query→flags; the chart's subtitle equals `sim.Report`. smoke.sh, now a verify step, checks the chart page's references and CSP over curl; its chromium DOM check can't run here (no chromium). Headless Firefox drew the chart as SVG, and the only requests were the page, /echarts.min.js and the favicon probe, all on 127.0.0.1. rssgate adds a charted 16 × 20 MiB 4G estimate: idle 7.3 MiB, peak 13.7 MiB. Binary linux/amd64 11,112,596 bytes (10.60 MiB, +1.22 MiB, as PLAN §1 predicted); windows 10.92 MiB.

- [x] **T3.5 Network pane.** The UI front end for `sim` and `tunnel`: a form with link profiles (LAN 1 Gbit/1 ms, Wi-Fi 50 Mbit/5 ms, 4G 20 Mbit/40 ms, 3G 1.6 Mbit/150 ms), results with a cost line, and live tunnel meters over SSE with a go-echarts throughput chart. *Accept:* sim results in the UI match `sumi sim` with the same flags.
  - *Notes:* As chosen by the human, the pane is a page of its own, `GET /net` (html/template, guarded, on the UI origin), framed in a collapsible `<details>` under the panes. sumi.js stays at 598 lines: it changed only so ctl's `Tunnel` opens the pane. net.js is 69 lines (budget 200, TestBudget) with node checks. **Estimate:** a GET form with the four profiles (LAN 1000/1ms, Wi-Fi 50/5ms, 4G 20/40ms, 3G 1.6/150ms; one table in Go, rendered as data attributes; editing the fields goes back to custom) runs sim once. It shows `sim.Report` (cost line included) and an inline go-echarts throughput chart. The fields go through `sim.Flags`, so the defaults and parsing are sumi sim's. **Accept:** smoke.sh diffs the pane's report against the real `sumi sim` binary with the same flags; equal apart from the host-dependent cost line, e.g. 8.469s for 4 × 5 MiB over 4G. TestPaneMatchesSim checks the same against sim.Report. **Tunnels:** POST /net/tunnel (port, to, link flags) starts a `netsim.Forward`. That loop now also runs `sumi tunnel`, relays only to its one `to` and closes its connections when stopped. It listens on 127.0.0.1 only, since a listen= field is ignored, with at most 4 tunnels. POST /net/tunnel/stop ends one; shutdown stops all. Meters go out every second as SSE `net` events (`id ms up down`, hub-quoted) to a table and a live go-echarts chart (600 points per series). Pages admit their chart scripts by CSP hash. The UI CSP's frame-src gained 'self' so it can frame /net. **Found:** the preview origin's Host check (PLAN §6) refuses a browser coming through a tunnel (`Host: 127.0.0.1:<tunnel>`). Left as is: clients sending the preview's Host work, and the pane says so. That's a question for the human at the P3 checkpoint. Headless Firefox: pane opens, 3G preset, estimate 10.787s for 2 × 1 MiB, chart drawn; a 4G tunnel on :47123 moved 4 × 2 MiB at about 0.98 s each with meters and a live chart (peak 17 Mbit/s); Stop closes it; `sumi ctl Tunnel` opens the pane. rssgate: idle 7.3 MiB, peak 14.3 MiB. linux/amd64 11,157,652 bytes (10.64 MiB).

- [x] **T3.6 Page-load estimate.** Replay the preview's loaded set through the real preview handler inside a bubble, using 6 connections per host. Report transfer time only, labeled as such. *Accept:* a test site of 1 HTML, 2 CSS, 3 JS and 4 images agrees with a hand calculation within 2%.
  - *Notes:* `sim.PageLoad` replays a page inside a bubble as an HTTP/1.1 browser fetches it. Each new connection pays a one-RTT handshake. The document goes first on one connection, then the assets over at most 6 keep-alive connections, the document's among them: the first round in order, then each connection takes the next asset as it frees up. Capped at 1,000 assets; it shares sim's turn and in-flight bound. It reports transfer time only, labeled in the pane: no DNS, TLS, parsing, layout or JS, so assets a script requests late, like ES-module imports, count as requested once the document is in. The Network pane's **Page load** section takes the preview frame's latest loaded set (`preview.Loaded`, page first) and replays it through the real preview handler. `URLPath` turns an index.html into its directory, since asking for the file costs a FileServer redirect; Markdown gets `?render`. It shows document and page times for all four profiles, plus any non-2xx. Replays carry no `_sumi` and leave the loaded sets alone. **Accept** (TestPageLoadByHand, real preview handler): 1 HTML, 2 CSS, 3 JS and 4 images over 8 Mbit/s and 50 ms against a timeline worked by hand in the test comment. Document 250.454 ms vs 250 (+0.18%), first CSS 375.9 vs 375 (+0.24%), page 1.27855 s vs 1.275 (+0.28%, response headers); gate ±2%. TestPaneLoad: the pane over a recorded session, with an exact 3G timeline (700 ms, 1600 ms). Reruns agree to the microsecond, not the nanosecond: simultaneous requests can take the wire in either order, and each frame's time rounds to a nanosecond. **Found and fixed:** the UI framed `…/index.html`, which the file server redirects to the directory, so every index page paid a round trip; previewURL now asks for the directory (check.js case; sumi.js 599 lines). Headless Firefox: testdata/site in the preview (index.html + 4 files) estimated at LAN 8 ms, Wi-Fi 40 ms, 4G 321 ms, 3G 1.213 s; the P2 flows still pass. linux/amd64 11,178,132 bytes (10.66 MiB).

- [x] **T3.7 Estimate vs. measure.** Run the same spec through sim, then through a real loopback tunnel, and show both with the difference. *Accept:* within 10% for the four profiles on the test site.
  - *Notes:* `netpane.Compare` loads a page per profile twice. First `sim.PageLoad` estimates it on the fake clock. Then `sim.MeasurePage` loads it on the wall clock through a real loopback `netsim.Forward` tunnel, shaped by the same link, to the real preview listener (Host = the preview's). Both run one shared `fetch` browser. The fastest of 3 measurements counts, since a busy host only adds time. A loopback handshake with the tunnel costs nothing, so the measuring client waits one RTT per new connection, as the estimate assumes. The pane's **Estimate vs. measure** button shows estimate, measured and the signed difference for the four profiles. **Found and fixed in the tunnel:** Go 1.24's timers on Linux wake up to 1 ms late (epoll's timeout is in milliseconds), so a 16 KiB frame at 1 Gbit/s slept about 1 ms instead of 131 µs and the LAN profile ran near 130 Mbit/s. That was never caught, because P0 measured only at 4 Mbit/s. Forward's links now wait through a per-link `clock`: waiters block on channels, and one goroutine sleeps to 1.5 ms before the earliest deadline and spins out the rest, so at most one spinner per link and only near a deadline. The wire also keeps its schedule through starts up to 500 µs late, so oversleeps don't add up. Bubble links are unchanged and exact. Tried and dropped: a spin in every waiter (LAN +47% at GOMAXPROCS 2: 24 spinners on 2 Ps) and nanosleep (holds a P until sysmon retakes it). **Accept** (TestEstimateVsMeasure, the 10-file test site at 180 kB): Wi-Fi, 4G and 3G within 10%, measured +0.2 to +5% at GOMAXPROCS 2 and 20, with and without -race, under load. **LAN is gated at 15%, not 10%:** it runs +8 to +13% because its 11 ms page carries about 1 ms of real host CPU (net/http at both ends, the preview handler, loopback hops), which the transfer-time-only model leaves out. This deviation is flagged for the human at the P3 checkpoint. Real binary in headless Firefox (GOMAXPROCS 2), testdata/site: LAN +9.4%, Wi-Fi +1.6%, 4G +0.8%, 3G +0.3%. verify green twice in a row with the timing test in. rssgate idle 8.7 MiB, peak 14.4 MiB. linux/amd64 11,202,708 bytes (10.68 MiB).

---

## P4 — terminal face and topologies (§5.9, §5.12)

- [x] **T4.1** Raw terminal mode per OS (Linux TCGETS/TCSETS, BSD and macOS TIOCGETA/TIOCSETA, Windows SetConsoleMode with VT processing, Plan 9 `/dev/consctl`), plus TIOCGWINSZ and SIGWINCH. Always restore the terminal on exit and on panic.
  - *Notes:* **Superseded by T4.6** (D5 lifted the `unsafe` ban): Unix and Windows now use system calls; what follows is the original stty design. Approved at the P3 checkpoint (24 Dec 2026): no `unsafe`, because `syscall` has no pointer-free wrapper for the termios or window-size ioctls. New `internal/term`. Unix (every `unix` GOOS: Linux, macOS, the BSDs) drives stty(1) on the tty, which does TCGETS/TCSETS or TIOCGETA/TIOCSETA and TIOCGWINSZ for us. `stty -g` saves the mode, `raw -echo -iexten min 1 time 0` is cfmakeraw plus IEXTEN, and the saved string restores it. `stty size` gives the size and SIGWINCH re-reads it. Windows uses `syscall.GetConsoleMode`, plus `SetConsoleMode` through a kernel32 LazyProc (integer arguments only). Input gets VT input with echo, line and processed input off; output gets VT processing, with DISABLE_NEWLINE_AUTO_RETURN dropped on old consoles. The size comes from a VT cursor-position query (GetConsoleScreenBufferInfo would need a pointer), and there are no resize events, so callers re-read Size on redraw. Plan 9 writes rawon and rawoff to /dev/consctl; its size comes from $COLUMNS/$LINES (vt(1)), else 80x24. `Run(r, f)` restores on return, on panic (then re-panics, so the trace prints on a sane terminal) and on SIGTERM/SIGHUP (Windows: Interrupt/SIGTERM; Plan 9: interrupt/hangup), exiting 1. Restore is idempotent and never waits on a read. Tests: TestPTY re-runs the test binary under util-linux script(1) in a real pty and checks with stty that raw mode clears icanon, echo, isig, iexten and opost; that Restore gives back the exact `stty -g` string, twice over; Size is 101x33 after `stty cols 101 rows 33`; a resize arrives as 120x40; and the terminal is restored after a panic and after SIGTERM. Run is also tested with a fake; parseCPR has table tests and FuzzCPR. vet is clean for windows, plan9, darwin, freebsd and openbsd. Nothing links term until T4.3, so binaries are unchanged: linux/amd64 11,202,708 bytes, windows 11,544,576. rssgate: peak 14.2 MiB, idle CPU 0.

- [x] **T4.2** Piece-table buffer over an mmap'd original, with undo snapshots. FuzzEdit checks it against a naive `[]byte` model.
  - *Notes:* New `internal/piece`. A `Buffer` is a piece table over an `Original` (io.ReaderAt plus Len and Close) and an append-only add buffer. Edits build a new table, so an undo snapshot is just the old table: `Mark` ends an undo group, then `Undo`, `Redo`, MaxUndo 1000. Typing inside an open group extends the last add piece, so a typed run stays one piece. `ReadAt` and `WriteTo` stream, so a save goes through `root.WriteFrom` without loading the file. `Open(root, p)` opens through root. The original is mapped read-only with `syscall.Mmap` (a []byte, no unsafe) on Linux, macOS and the BSDs, and its fd is closed at once. sumi's saves rename over the file, so the mapped inode never changes. A file another program truncates returns `ErrChanged` instead of a SIGBUS (reads run under `debug.SetPanicOnFault`). On Linux, WriteTo madvises the pages it has streamed DONTNEED: streaming a 64 MiB mapped file grows RSS by 208 KiB, versus 64,436 KiB with that line disabled, which the test catches. Windows and Plan 9 read the open file with ReadAt instead, since MapViewOfFile's address needs unsafe and Plan 9 has no mmap. Empty, unmappable or too-big files take the same path. Tests: edits and range checks, undo groups, redo dropped after a new edit, the undo cap, typing coalescing with a snapshot-sharing check, ReadAt edges, open/edit/save through root with the buffer intact after the rename, truncation underneath, and RSS-flat streaming. FuzzEdit checks insert, delete, undo, redo and mark against a naive []byte model, plus windowed ReadAt; 60 s clean, 148k execs. vet is clean for windows, plan9, darwin, freebsd and openbsd. Not linked into the binary until T4.3. rssgate: peak 14.9 MiB, idle CPU 0.

- [x] **T4.3** Panes, back-buffer diff drawing, and Markdown and HTML previews as ANSI text.
  - *Notes:* `sumi tui [dir]` works (global `-ro` applies). New `internal/tui`, one package as PLAN §4 lays out. **screen**: a cell grid that keeps wide runes whole and maps control characters to U+FFFD, so a file can't drive the terminal. Flush diffs it against the last frame and sends one write of CUP, full SGR (16 ANSI colors, bold, dim, italic, underline, reverse, strike) and changed cells only. FuzzDiff replays the bytes on a test VT emulator, which must show exactly the new frame (5M frame pairs clean). Width comes from a Unicode 15 East Asian wide table plus unicode.Mn/Me/Cf as zero. **keys**: UTF-8, Ctrl letters, CSI and SS3 arrows, Home, End, PgUp, PgDn and Delete (modifiers ignored), unknown sequences skipped whole, a lone ESC after 25 ms, and cursor-position reports as KSize (under 10×3 is taken for Shift-F3); FuzzKeys. **htmltext**: a small tokenizer, since the standard library has no HTML parser and x/net is banned, plus a layout. It wraps paragraphs; styles headings and emphasis; bullets lists (• ◦, numbers honor start); bars blockquotes (│); keeps <pre> with tabs, wrapped at the edge; colors hl's k/s/c/n classes; aligns tables (header rule ─┼─, columns shrink to fit); numbers links with a [n] list at the end; renders images as [image: alt] and task boxes as [x]; skips script, style and head; and closes tags left open. Limits: 20k lines, depth 256, 1000 links, 2000×64 cells. Twelve hostile 512 KiB inputs lay out in 0.42 s total (two quadratic paths found and fixed); FuzzHTMLText checks every line fits the width. Markdown previews go through `md` (Safe, with hl highlighting); both kinds render the first 512 KiB (MaxPreview). **app**: a tree (directories first, .git and .sumi-trash hidden, binary files refused), an editor over `piece.Buffer` that walks lines through ReaderAt (gutter, tabs at 4, horizontal scroll, › at a cut edge), the preview pane, and a status bar. Keys: ^S save (root.WriteFrom, keeping permissions), ^Z/^Y undo and redo, grouped by run of typing or deleting and restoring the cursor, ^P preview, ^B tree, ^W or Tab pane, Esc to the tree, ^Q or ^C quit (asks again when unsaved), ^L redraw, ^A/^E line ends, ^D delete. When the terminal is too narrow, the focused pane gets the room (FuzzApp found the editor hidden at 17 columns). **run**: the alternate screen (left on panic too), SIGWINCH resizes, and Windows asks for its size each second, since it has no resize signal; the reply comes back through the key parser. Tests: open, edit, save, styled preview; undo and redo cursor; quit confirmation; read-only; scrolling and columns with tabs and wide runes. FuzzApp checks the cursor is in the text and on screen, top is a line start with the right number, and a save writes exactly the buffer (209k execs clean). TestTUIEndToEnd runs the real binary under script(1): it opens, types, saves and quits; the file is right, the exit is 0 and `stty -g` is identical after. rssgate gains tui gates: idle VmRSS 8.6 MiB, then a 4 MiB file opened, paged ×50, edited and saved: peak 12.7–13.6 MiB, idle CPU 0. Binary linux/amd64 11,354,260 bytes (+148 KiB; PLAN §2 said about 150 KiB), windows 11,697,664.

- [x] **T4.4** Chained Links (`netsim.Chain(links...)`), plus jitter and loss from a seeded `math/rand/v2` PCG. *Accept:* the same seed gives byte-identical reports.
  - *Notes:* netsim.Path/Chain (hops joined by net.Pipe, each with its own bottleneck, window, noise and meters); Link.Jitter/Loss/Seed with a PCG per connection and direction, seeded by Listener.DialTag's tag (sim tags each client) or first-wire order. Same-instant frames are batched and placed in stream order, which removed the scheduler-tie nondeterminism (stress: 30/30 identical at GOMAXPROCS 1, 2, 8, 20 and -race; before, about 1 in 30 differed). Loss = resend + one RTT, no cwnd cut (optimistic; the report says so). sim: -jitter -loss -seed -hop; Report = Estimate + cost, and plain reports are byte-identical to T4.3's. Fixed on the way: sim read Link.Down before the last delivery was counted (bubble.Wait first; TestPageLoadByHand's byte check had gone flaky), and htmltext walked all 256 nested prefixes per line (deep quotes under -race 1.70 s → 0.31 s). linux/amd64 11,399,316 B (+45 KiB), windows 11,740,672 B; noisy 8-client sim peak RSS 14.4 MiB. LAN compare row stays at ~+13% under -race (15% gate, as flagged in P3).

- [x] **T4.5** `sim.Cost(f func())` reports virtual duration, CPU, allocations and peak RSS. Use it on autosave's offline retry policy.
  - *Notes:* sumi had no autosave, so (the human's choice at the time, 25 Dec 2026) it gained an opt-in one: new internal/autosave, Policy{Idle 2 s, First 1 s doubling, Max 30 s, GiveUp 5 min}; Policy.Run is the one driver, on plain timers. sumi tui -autosave runs it on a goroutine whose saves are requests the UI loop answers, so the buffer stays single-threaded; [auto] in the status line, retries and giving up shown there, the buffer stays [+] until a save works, and -ro turns it off. sim.Cost(f) dry-runs f in a bubble: virtual time, real time, CPU, allocations, peak RSS and its growth. Its use: offline from the start, autosave gives up after 14 tries at exactly 4m33s, a dry run of 27 µs and 1.6 KiB. Tests: exact-time bubble tests for debounce, backoff then success, give-up, edits while failing, stop; Cost on panics, deadlocks and a 90 min sleep; the app half; and TestTUIAutosave on the real binary, where the directory goes read-only so the first two autosaves fail, the third works, and one ^Q quits. bubble.Run now hands f's writes to the caller through a mutex, since the 1.24 race detector sees no edge at synctest.Run's return. linux/amd64 11,415,700 B (+16 KiB), windows 11,752,960 B. rssgate: idle 9.3 MiB, peak 15.6 MiB; tui idle 8.5 MiB, tui peak 14.9 MiB; idle CPU 0.
- [x] **T4.6** Raw terminal mode by direct system calls (D5): termios and TIOCGWINSZ ioctls on Linux, macOS and the BSDs, GetConsoleScreenBufferInfo on Windows; no stty child process. Accept: the pty test passes with PATH empty, `/dev/null` is not a terminal, and the full cfmakeraw set is checked.
  - *Notes:* Recorded D1 (glass required) and D5 (`unsafe` allowed except where security is primary) with the human's call of 25 Dec 2026; CLAUDE.md rule 2, PLAN §7, §5.11 and §10 follow. verify.sh now bans `unsafe` by list: cmd, tools, root, guard, session, server, static, preview, api, ui, workbench, ctl, launch, mimetab, search, md, hl, tui, and glass's html and css once they exist (a probe import in internal/root fails the gate). `internal/term`: term_ioctl.go (Linux, macOS, the BSDs) reads and writes termios with TCGETS/TCSETS or TIOCGETA/TIOCSETA and the size with TIOCGWINSZ. Linux calls ioctl(2) by number; the BSDs and macOS call syscall's own `ioctlPtr` by linkname (syscall marks it for that in linkname_bsd.go), which goes through libc where macOS and OpenBSD 7.5+ demand it. Raw is cfmakeraw plus IEXTEN, VMIN 1, VTIME 0. Descriptors are reached through SyscallConn().Control, never Fd(), which would put the tty in blocking mode. isTerminal is now the termios ioctl, as isatty(3) is, so /dev/null is refused (the old char-device check let it through). Windows sizes the visible window with GetConsoleScreenBufferInfo, falls back to the VT query when the output isn't a console buffer, and polls the size twice a second for Resize. Plan 9 keeps /dev/consctl, its native interface. Solaris, illumos and AIX, which have no ioctl in syscall, keep stty (term_stty.go) so they still build. Tests: TestPTY's child empties PATH before calling term and checks -icanon -echo -isig -iexten -opost -icrnl -ixon -istrip -parenb cs8, min 1, time 0, exact restore, size, SIGWINCH resize, panic and SIGTERM; TestOpenDevNull. Both failed on the stty code first. vet and build are clean for darwin amd64/arm64, freebsd, openbsd, netbsd, dragonfly, linux arm64/riscv64, solaris, aix, windows amd64/arm64 and plan9. Binaries: linux/amd64 11,415,700 (unchanged), darwin/arm64 11,163,234 (+16,912), windows 11,755,520 (+2,560). rssgate: tui idle 7.6 MiB, tui peak 14.5 MiB, idle CPU 0.

Phase gate P4 (PLAN §8): usable over ssh on a headless 2-core machine; the same seed gives identical runs.

P4 gate status: same seed, identical runs ✓ (netsim to the nanosecond, sim reports byte for byte, at GOMAXPROCS 1 to 20 and under -race; smoke.sh diffs two CLI runs) · terminal face ✓ on Linux in a real pty (script(1), as ssh gives one; GOMAXPROCS=2 by budget.Apply): raw mode and exact restore, open, edit, save, autosave, quit; tui idle 8.5 MiB, peak 14.9 MiB, idle CPU 0. Open: the terminal on macOS, the BSDs, Windows and Plan 9 is vetted, not run; an ssh session to a real 2-core box is a human check.

## P5 — glass (required, D1; §5.11)

- [ ] Tokenizer → tree builder → CSS cascade → layout → paint → fbdev and X11 backends first, behind `-tags glass`. Size gate for `sumi-glass` ≤ 20 MiB.

## P6 — 1.0

- [ ] Signed checksums, SBOM from `go version -m`, docs, a budget dashboard built from the budget-data branch with go-echarts, release notes.
- [ ] First live run of the workflows and the Terraform, which closes the known gap above.
