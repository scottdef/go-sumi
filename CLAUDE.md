# sumi — instructions for Claude Code

sumi is one static Go binary: file explorer, editor, static web server, and live
Markdown/HTML/CSS/JS preview in the host browser, plus a network lab (`sumi sim`,
`sumi tunnel`) built on `testing/synctest` bubbles.

- **Design:** `docs/PLAN.md` (the why).
- **Work queue:** `docs/TASKS.md` (the what, in order).
- **Done means:** `scripts/verify.sh` exits 0.

## Toolchain: Go 1.24.13 exactly

- Use go1.24.13 and nothing newer. Release builds use `GOEXPERIMENT=synctest`, which doesn't exist in Go 1.26 or later. With a newer Go you get `unknown GOEXPERIMENT synctest`.
- Check with `go version`. If it isn't go1.24.13, run `scripts/toolchain.sh`, which builds it from GitHub's source release with any newer Go (about 2 min), then put the PATH line it prints into effect.
- Keep `GOTOOLCHAIN=local` (set in `.claude/settings.json`). Never edit go.mod's `go` line, add a `toolchain` line, or run `go get go@…`.
- No API newer than 1.24. `go vet` (the stdversion analyzer) reports any use. For APIs that arrive in 1.25, write a `//go:build go1.25` file paired with a `!go1.25` fallback, as `internal/root/rename_go1{24,25}.go` does.

## Commands

| Command | What it does |
|---|---|
| `scripts/verify.sh` | every gate: gofmt, vet ×2, test plain, test with the experiment and `-race`, fuzz smoke, build, sizegate, dependency check |
| `go test ./...` | plain mode; bubble-only tests are skipped by build tag |
| `GOEXPERIMENT=synctest go test -race ./...` | bubble mode: exact-time tests, netsim, sim |
| `scripts/build.sh` | 10 targets into `dist/`, reproducible. `SYNCTEST=0` builds without the experiment |
| `go run ./tools/sizegate budget.txt dist/` | size gate: 16 MiB per binary |
| `scripts/fuzz.sh 30s` | every Fuzz target |
| `exp/bench/run.sh` | re-measures PLAN §1 (its own module) |

## Hard rules

1. **Dependencies.** Only the standard library, plus `github.com/go-echarts/go-echarts/v2`, which arrives in task T3.4 and no earlier. No `golang.org/x/...`, no testify, no other module. `verify.sh` checks the linked dependencies with `go version -m`.
2. **Banned in sumi's code:** `mime` (it reads host files at runtime; use `internal/mimetab`) and `text/template` for HTML (use `html/template`). **`unsafe` is treated like the standard library (D5)**, except where security is the primary concern: it stays banned in `cmd/`, `tools/`, the PLAN §6 control packages (root, guard, session, server, static, preview, api, ui, workbench, ctl, launch, mimetab, search) and every parser of untrusted bytes (md, hl, tui, glass's html and css, glass's x11 and wayland, which decode what an X server or a compositor sends). `verify.sh` holds that list; add a new package to it when security is its main job. Where `unsafe` is used, say why in a comment.
3. **Every file operation goes through `internal/root`.** Never pass a user-supplied path to `os.Open`, `os.Create` or `os.Rename`.
4. **Every UI route goes through `guard.Wrap`.** The preview origin is read-only: GET and HEAD, plus its own Host check.
5. **Bind to 127.0.0.1 by default.** Only `sumi serve -addr` and `sumi tunnel -listen` may bind elsewhere, and only when the user asks.
6. **Budgets.** The ceiling is 32 MiB of disk and RAM. CI gates: binary ≤ 16 MiB, idle RSS ≤ 12 MiB, peak RSS ≤ 24 MiB. `sumi-glass` (sumi plus glass) has its own: binary ≤ 20 MiB (PLAN §9) and idle RSS ≤ 18 MiB (the human's decision, 25 Dec 2026); its peak gate is the same 24 MiB. `budget.Apply(20)` sets `GOMAXPROCS=2`, the 20 MiB soft heap limit and `GOGC=50`. Stream file I/O; never read a whole user file into memory to serve or save it.
7. **Output is text by default.** `-json` is an option, never the default (Acme and Plan 9 lineage).

## Code that runs in a synctest bubble (internal/bubble, netsim, sim, and their tests)

- Import `testing/synctest` only in `internal/bubble` and in `_test.go` files tagged `//go:build goexperiment.synctest`. Every other caller goes through `bubble.Run` and `bubble.Wait`. Without the experiment, `bubble/stub.go` returns `ErrUnavailable`.
- Use only in-memory connections (`netsim.Pipe`, `netsim.Listener`). A goroutine waiting on a real socket stops the fake clock, and the run hangs.
- Wait for goroutines with channels, not `sync.WaitGroup`: in 1.24, `WaitGroup.Wait` doesn't count as durably blocking.
- Never hold a `sync.Mutex` across a sleep or a channel operation.
- Create channels, timers and goroutines inside the bubble that uses them.
- Recover panics inside simulated goroutines. Only a deadlock comes back as an error from `bubble.Run`.
- CPU time is zero on the fake clock. Measure cost with `budget.CPU()` and `budget.PeakKiB()`, never with `time.Since` inside a bubble.
- Assert exact times in bubble tests (`==`, not ranges). That determinism is the point.

## Conventions

- **Packages:** small `internal/` packages, each with a one-line doc comment; `cmd/sumi` only parses flags and dispatches.
- **Comments:** comment the why, not the what. Errors are wrapped with the package name: `fmt.Errorf("root: …: %w", err)`.
- **Tests:** next to the code. HTTP handlers get `httptest` table tests. Parsers get a Fuzz target. Anything with a timer gets a bubble test.
- **Commits:** one task per commit, subject `T1.3: server timeouts with exact-time tests`, and `scripts/verify.sh` green before each commit. Don't push or open PRs unless asked.
- **After each task:** tick it in `docs/TASKS.md` and record any measured sizes and RSS in the task's Notes line.

## Stop and ask the human before

- adding any dependency, raising the Go version cap, or dropping `GOEXPERIMENT=synctest`;
- loosening a security control in PLAN §6 or a budget in `budget.txt`;
- changing a decision listed under "Open decisions" in `docs/TASKS.md`.
