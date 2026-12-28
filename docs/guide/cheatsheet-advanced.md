# Advanced cheat sheet

Scripting, link models, building, releasing and budgets. The basics are on the [cheat sheet](cheatsheet.md).

## Scripting `sumi ctl`

| Command | Does |
|---|---|
| `sumi ctl -list` | running workbenches: `pid address tree` |
| `sumi ctl -pid 4242 Mem` | talk to one workbench when several run |
| `sumi ctl -json Look notes` | `[{"cmd":"Look notes","ok":true,"out":"…"}]` |
| `sumi ctl -` | one command per stdin line, in order: `printf 'Get a.md\nPreview a.md\n'` piped in |
| `sumi ctl Get "my notes.md"` | Go-quoted arguments for paths with spaces |
| `sumi ctl help` | the command list, from the running sumi |

- `sumi ctl` picks the workbench whose tree holds the current directory. Run it from inside the tree, or pass `-pid`.
- Paths are relative to the top of the tree, wherever in it you run `sumi ctl`: from `lib/`, it is `Get lib/greet.js`, not `Get greet.js`.
- A failed command's line starts with `?`, and `sumi ctl` exits 1.
- Discovery files live in `$XDG_RUNTIME_DIR/sumi/<pid>` (else your cache folder's `sumi/run/`), mode 0600 in a 0700 folder.

From the top of the tree, open whatever file the last build broke:

```sh
go build ./... 2>&1 | awk -F: '/\.go:[0-9]+/ {print $1; exit}' | xargs -r sumi ctl Get
```

Preview every Markdown file that changed in the last commit (with the tree at the top of the repository):

```sh
git diff --name-only HEAD~1 -- '*.md' | sed 's/^/Preview /' | sumi ctl -
```

## `-exec`: tag lines as a build system

| Tag line | Does, with `sumi -exec` |
|---|---|
| `go test ./...` | run tests in the open file's folder; `file.go:12:` lines are clickable in +Errors |
| `make` | any shell command: `sh -c` on Unix, `cmd /c` on Windows, `rc -c` on Plan 9 |
| `grep -n TODO *.go` | addresses relative to where it ran, still clickable |

From `sumi ctl`, shell commands run at the top of the tree; quote globs so the workbench's shell expands them: `sumi ctl grep -n export 'lib/*.js'`. Each command may run 10 minutes and print 1 MiB.

## The HTTP API, with curl

The UI's own endpoints, for debugging and one-off scripts. They are internal and may change; `sumi ctl` is the stable interface.

```sh
url=http://127.0.0.1:38381/?t=PNEZLVOQPSFFMD2ZJLTPCN3K3K   # the printed URL
base=${url%%/\?t=*}
curl -s -c jar -o /dev/null "$url"                          # trade the token for the cookie
c() { curl -s -b jar "$@"; }

c "$base/api/ls?p=lib"                                      # f <size> <mtime> <name>
c -D hdr -o /dev/null "$base/f/README.md"                   # read; ETag in hdr
etag=$(awk 'tolower($1)=="etag:" {sub(/\r$/,"",$2); print $2}' hdr)
c -X PUT -H 'X-Sumi: 1' -H "If-Match: $etag" --data-binary @README.md "$base/f/README.md"
c "$base/api/search?q=export"                               # a streamed regexp grep
```

| Request | Answer |
|---|---|
| `GET /api/ls?p=lib` | `f 109 1798436516136774747 greet.js` per entry |
| `PUT /f/README.md` with the current `If-Match` | `204` |
| the same `PUT` again, now stale | `412`: the conflict bar's cue |
| a `PUT` without `X-Sumi: 1` | `403` |
| `GET /api/search?q=export` | `lib/greet.js:3: export const greet = …` lines, then `-- 2 matches in 2 files · 6 files searched` |

## Link math for `sim`

| Quantity | Formula | Example |
|---|---|---|
| serialization time | bytes × 8 ÷ rate | 16 MiB at 4 Mbit/s = 33.6 s |
| round-trip time | 2 × `-latency`, plus each hop's | 50 ms one-way = 100 ms |
| one connection's ceiling | min(rate, window ÷ RTT) | 256 KiB ÷ 100 ms = 2.5 MiB/s |
| window that fills a link | rate × RTT | 1 Gbit/s × 100 ms ≈ 12 MiB |
| in-flight cap | clients × window ≤ 16 MiB | 64 × 256 KiB is the limit |

| Run | Shows |
|---|---|
| `sumi sim -mbit 1000 -latency 50ms -window 256 -mib 100` | window-limited: 40.152 s |
| the same with `-window 4096` | 2.603 s |
| `sumi sim -mbit 0 -latency 100ms -mib 1` | latency only: 1 s, four round trips plus the request |
| `sumi sim -clients 8 -mib 2 -mbit 4 -latency 80ms` | a shared bottleneck: first 33.487 s, last 33.717 s |
| `sumi sim … -jitter 10ms -loss 1 -seed 7` | jitter and loss, identical for the same seed |
| `sumi sim -mbit 100 -latency 2ms -hop mbit=20,latency=15ms -hop mbit=200,latency=40ms,loss=0.5 -mib 8` | three links; the 20 Mbit/s hop decides |

Hop spec: `mbit=N,latency=D[,window=KiB][,jitter=D][,loss=%]`. The first link (the plain flags) is the client's; each `-hop` is one further toward the server.

What the model leaves out: TCP slow start, congestion control and HTTP/2. A loss costs a resend and a round trip, with no window cut. Use **Estimate vs. measure** in the Network pane to see the gap for your own pages.

## Tunnels

```sh
sumi tunnel -to 127.0.0.1:8080                                   # 10 Mbit/s, 50 ms, on 127.0.0.1:9000
sumi tunnel -listen 127.0.0.1:9001 -to 127.0.0.1:8080 -mbit 1.6 -latency 150ms   # 3G
sumi tunnel -listen 0.0.0.0:9000 -to 10.0.0.5:80 -mbit 20 -latency 40ms          # 4G, open to the LAN
curl -H 'Host: 127.0.0.1:8080' http://127.0.0.1:9001/          # to a sumi on loopback, name its address
```

A tunnel forwards only to its `-to`. Through one, a server that checks `Host` (any sumi on loopback) needs the upstream's address in the header; a browser can't send that, so browse through tunnels to servers that don't check, such as `sumi serve` on a non-loopback address in a private network.

## Environment

| Variable | Effect |
|---|---|
| `GOMAXPROCS` | overrides sumi's 2 |
| `GOMEMLIMIT` | overrides the soft heap limit (`-mem`, default 20 MiB) |
| `GOGC` | overrides sumi's 50 |
| `XDG_RUNTIME_DIR` | where `sumi ctl` discovery files go |
| `WAYLAND_DISPLAY`, `DISPLAY` | which glass backend `auto` picks |
| `XAUTHORITY` | the X cookie file glass reads (else `~/.Xauthority`) |

## Building

| Command | Does |
|---|---|
| `scripts/toolchain.sh` | build Go 1.24.13 from source with any newer Go; prints the `PATH` line |
| `scripts/verify.sh` | every gate; exit 0 means good. `FUZZTIME=30s` lengthens the fuzz smoke |
| `scripts/build.sh` | all 17 binaries into `dist/`, reproducibly |
| `TARGETS=linux/arm64 GLASS=0 scripts/build.sh` | just one plain binary |
| `GLASS=0 scripts/build.sh` | skip the sumi-glass binaries |
| `SYNCTEST=0 scripts/build.sh` | build without the experiment, and without `sim` |
| `VERSION=v1.1.0 scripts/build.sh` | stamp the version |
| `go test ./...` | plain mode; bubble-only tests are skipped |
| `GOEXPERIMENT=synctest go test -race ./...` | bubble mode: exact-time tests, netsim, sim |
| `go test -tags glass ./cmd/sumi ./internal/glass/...` | glass's tests |
| `scripts/fuzz.sh 30s` | every Fuzz target, 30 s each |
| `go run ./tools/sizegate budget.txt dist/` | the size gate |
| `scripts/rssgate.sh` | memory and idle-CPU gates (Linux) |
| `exp/bench/run.sh` | re-measure what Go features cost |

Release builds use `CGO_ENABLED=0 GOEXPERIMENT=synctest go build -trimpath -buildvcs=false -ldflags "-s -w -buildid= -X main.version=$VER"`.

## Releasing and verifying

| Command | Does |
|---|---|
| `scripts/release.sh` | binaries, an SPDX SBOM each, `SHA256SUMS`, and a signature when given a key |
| `SIGN_KEY_FILE=sumi.sec scripts/release.sh` | sign with a key file (CI uses the `SUMI_SIGNING_KEY` secret) |
| `go run ./tools/sign -G -p my.pub -s my.sec -c "my key"` | make a key pair; it refuses to overwrite a file |
| `go run ./tools/sign -C -p keys/sumi.pub -x SHA256SUMS.sig` | check the signature and every file listed |
| `signify -V -p sumi.pub -m SHA256SUMS` | the same signature check, with signify |
| `go version -m sumi-linux-amd64` | the build info: Go version, `X:synctest`, the one dependency |

See [Releasing](../RELEASING.md) for the whole workflow.

## Budgets

| Gate | Limit | 1.0 measured |
|---|---|---|
| sumi binary | 16 MiB | 10.9 MiB |
| sumi-glass binary | 20 MiB | 13.1 MiB |
| idle RSS: workbench · tui · glass | 12 · 12 · 18 MiB | 8–10 · 8 · 14 MiB |
| peak RSS, any face | 24 MiB | 15 · 12 · 18 MiB |
| idle CPU | 1 tick in 10 s | 0 |
| sim in flight | 16 MiB | |
| a save's body | 16 MiB | |
| a file shown in the browser editor | 4 MiB, then read-only | |
| a document in glass | 4 MiB | |
| a shell command's output | 1 MiB, 10 minutes | |

The history of every gate is on the `budget-data` branch, in `history.csv`, charted by its `index.html`.
