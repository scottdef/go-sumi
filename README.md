# sumi

sumi is one static Go binary that turns a directory into a workbench:

- a file explorer and editor;
- a static web server;
- a live preview of Markdown, HTML, CSS and JavaScript;
- a small network lab that estimates and shapes transfers.

It runs offline, needs nothing installed, and fits in 32 MiB of disk and
memory.

```
sumi ~/notes              # the workbench, in your browser
sumi tui ~/notes          # the same tree, in a terminal
sumi glass README.md      # read documents with no browser (sumi-glass builds)
sumi serve -spa ./site    # a read-only static site on 127.0.0.1:8080
sumi sim -mbit 4 -latency 80ms -clients 8 -mib 2   # what would 8 downloads cost?
```

## Three faces

| Face | Command | Draws with | Good for |
|---|---|---|---|
| **Workbench** | `sumi [dir]` | your browser, on 127.0.0.1 | editing, live preview, JavaScript, the Network pane |
| **Terminal** | `sumi tui [dir]` | any terminal, ssh included | a headless machine; Markdown and HTML previews as text |
| **Glass** | `sumi glass [file\|dir]` | its own renderer: Wayland, X11, the Linux framebuffer, Plan 9's rio, Windows GDI | reading docs where there is no browser |

The workbench opens your browser at a one-time URL. After that, a cookie
keeps the session, and the address bar shows `/`. Previews are served from
a second, read-only origin, so a page you preview can't reach your files.

Glass is in the `sumi-glass-*` binaries only. Plain `sumi` leaves it out to
stay smaller.

## Install

Download the binary for your system from the release page, then check it
(below). There is nothing else to install: no runtime, no configuration
files, no network access.

| System | sumi | sumi-glass |
|---|---|---|
| Linux amd64, arm64, riscv64 | ✓ | ✓ |
| macOS amd64, arm64 | ✓ | |
| Windows amd64 | ✓ | ✓ |
| Windows arm64 | ✓ | |
| FreeBSD, OpenBSD amd64 | ✓ | ✓ |
| Plan 9 amd64 | ✓ | ✓ |

On Linux and the BSDs, `chmod +x` it and put it on your PATH.

### Check a download

Each release carries `SHA256SUMS`, signed as `SHA256SUMS.sig`, and an SPDX
SBOM per binary (`<binary>.spdx.json`). The public key is `keys/sumi.pub`
in this repository. Take it from the repository, not from the release
page, since whoever controls a release controls the files beside it.

With OpenBSD's signify:

    signify -V -p sumi.pub -m SHA256SUMS
    sha256sum -c --ignore-missing SHA256SUMS

Or with only Go, which also works on Windows and Plan 9. It checks the
signature, then each file listed:

    go run ./tools/sign -C -p keys/sumi.pub -x path/to/SHA256SUMS.sig

`docs/RELEASING.md` explains how releases are made and signed.

## Budgets

CI enforces these on every push (`budget.txt`, `scripts/rssgate.sh`):

| | Gate | Measured at 1.0 (linux/amd64) |
|---|---|---|
| sumi binary | ≤ 16 MiB | 10.9 MiB |
| sumi-glass binary | ≤ 20 MiB | 13.1 MiB |
| workbench idle RSS / peak | ≤ 12 / 24 MiB | 8–10 / 15 MiB |
| tui idle RSS / peak | ≤ 12 / 24 MiB | about 8 / 12 MiB |
| glass idle RSS / peak | ≤ 18 / 24 MiB | about 14 / 18 MiB |
| idle CPU | ≤ 1 tick in 10 s | 0 |

The history is on the `budget-data` branch: `history.csv`, with
`index.html` drawing it.

## Security

sumi listens on 127.0.0.1 only. The one exceptions are `sumi serve -addr`
and `sumi tunnel -listen`, and only when you give them another address.

- Every request must name the exact `Host`, carry the session cookie, and,
  for writes, the `X-Sumi` header.
- Every file operation goes through Go's `os.Root`, so nothing can escape
  the tree.
- Deleting moves files to `.sumi-trash/`; nothing is erased.
- `-ro` refuses every write.

`docs/PLAN.md` §6 lists each threat and the test that covers it.

## Build from source

sumi needs **Go 1.24.13 exactly**: release builds use
`GOEXPERIMENT=synctest`, which later versions of Go removed. If you don't
have Go 1.24.13, `scripts/toolchain.sh` builds it from source with any
newer Go.

    scripts/verify.sh        # every gate; exit 0 means good
    scripts/build.sh         # all 17 binaries into dist/, reproducibly
    scripts/release.sh       # plus SBOMs and SHA256SUMS (and a signature, given a key)

The only dependency is `github.com/go-echarts/go-echarts/v2`, for the
Network pane's charts. `verify.sh` checks that it is the only module linked
into the binary.

## Documents

- The user guide, <https://scottdef.github.io/go-sumi/>: installation,
  a quick start, concepts, architecture, each face, the network
  simulator, Docker, and cheat sheets. Its source is plain Markdown in
  `docs/`, so `sumi glass docs/` reads it offline.
- `docs/MANUAL.md`: every command, flag and key.
- `docs/PLAN.md`: the design, and why.
- `docs/TASKS.md`: the work, task by task, with measurements.
- `docs/CHECKLIST.md`: the manual browser checks each release needs.
- `docs/RELEASING.md`: making, signing and checking a release.
- `docs/releases/`: release notes.

## License

MIT: see `LICENSE`. The bundled third-party parts keep their own
licenses:

- Apache ECharts: Apache-2.0, with its NOTICE in `internal/charts/assets/`.
- The Go fonts: BSD-3-Clause, printed by `sumi glass -licenses`.
- go-echarts: MIT.

`sbom.txt` lists them all.
