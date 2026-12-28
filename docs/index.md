# sumi

sumi (墨, ink) is one static Go binary that turns a directory into a workbench: a file explorer, an editor, a static web server, and a live preview of Markdown, HTML, CSS and JavaScript. It also carries a small network lab that estimates transfers on a fake clock and shapes real TCP with the same link model. It runs offline, needs nothing installed, and fits in 32 MiB of disk and memory.

![The sumi workbench: the tree, the editor on README.md, and its live preview](assets/img/workbench-markdown.png)

*The workbench in the browser: the tree, the editor, and the live preview of the file being edited.*

```sh
sumi ~/notes              # the workbench, in your browser
sumi tui ~/notes          # the same tree, in a terminal
sumi glass README.md      # read documents with no browser (sumi-glass builds)
sumi serve -spa ./site    # a read-only static site on 127.0.0.1:8080
sumi sim -mbit 4 -latency 80ms -clients 8 -mib 2   # what would 8 downloads cost?
```

## Three faces, one tree

| Face | Command | Draws with | Good for |
|---|---|---|---|
| [Workbench](guide/workbench.md) | `sumi [dir]` | your browser, on 127.0.0.1 | editing, live preview, JavaScript, the Network pane |
| [Terminal](guide/terminal.md) | `sumi tui [dir]` | any terminal, ssh included | a headless machine; Markdown and HTML previews as text |
| [Glass](guide/glass.md) | `sumi glass [path]` | its own renderer: Wayland, X11, the Linux framebuffer, Plan 9's rio, Windows GDI | reading docs where there is no browser |

All three edit or read the same directory, and the [network simulator](guide/network.md) (`sumi sim`, `sumi tunnel` and the Network pane) works from any of them.

## Where to start

- **New to sumi?** [Install it](guide/installation.md), then take the [quick start](guide/quick-start.md): ten minutes from download to a live-reloading page and your first network estimate.
- **Want to know how it works?** [Concepts](guide/concepts.md) explains the tree, the two origins, the fake clock and the link model. [Architecture](guide/architecture.md) shows the packages, the request path and the security model.
- **Running it in a container?** [Docker](guide/docker.md) has a tested Dockerfile (11 MiB image), a Compose file that puts your site behind a simulated 3G link, and the one trick the workbench needs.
- **Just need the keys?** The [cheat sheet](guide/cheatsheet.md) fits on a page; the [advanced cheat sheet](guide/cheatsheet-advanced.md) covers scripting, link models, builds and budgets. The [manual](MANUAL.md) lists every command, flag and key.

## What it promises

- **One file.** A static binary per OS and architecture, built reproducibly. No runtime, no configuration files, no network access. Charts come from an embedded copy of ECharts, never a CDN.
- **Small, and measured.** CI fails any change that makes the binary larger than 16 MiB or its idle memory larger than 12 MiB. sumi 1.0 measures 10.9 MiB on disk and idles at 8 to 10 MiB.
- **Local by default.** sumi listens on 127.0.0.1 only. Every request must name the exact Host and carry the session cookie, and writes need a header no other site can send. Every file operation is confined to the tree by Go's `os.Root`. Deleting moves files to `.sumi-trash/`.
- **Text first.** Every command prints plain text, and `-json` is there when a script wants it. The Acme-style tag line and `sumi ctl` speak the same commands.
- **Deterministic estimates.** `sumi sim` runs the real `net/http` stack over a modeled link inside a `testing/synctest` bubble, so a minute of transfer takes milliseconds and the same seed always gives the same answer.

## Platforms

| System | sumi | sumi-glass |
|---|---|---|
| Linux amd64, arm64, riscv64 | ✓ | ✓ |
| macOS amd64, arm64 | ✓ | |
| Windows amd64 | ✓ | ✓ |
| Windows arm64 | ✓ | |
| FreeBSD, OpenBSD amd64 | ✓ | ✓ |
| Plan 9 amd64 | ✓ | ✓ |

Glass is only in the `sumi-glass-*` binaries; plain `sumi` leaves it out to stay smaller. sumi 1.0 was run and tested on Linux. The other systems are cross-compiled and vetted, but not yet run on real machines: see the [release notes](releases/v1.0.0.md).
