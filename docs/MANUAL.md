# sumi manual

Every command, flag and key in sumi 1.0. `sumi -h` and `sumi <command> -h`
print the same flags. Output is plain text. Where a command offers `-json`,
that is an option and never the default.

Exit codes: **0** ok, **1** something failed while running, **2** a usage
error.

## Global flags

These go before the subcommand: `sumi -ro tui ~/notes`.

| Flag | Default | Meaning |
|---|---|---|
| `-ro` | off | read-only: refuse every write (workbench, tui) |
| `-no-open` | off | print the workbench URL but don't launch a browser |
| `-exec` | off | let `ctl` and tag lines run words that aren't sumi commands as shell commands, in the open file's directory |
| `-mem MiB` | 20 | soft Go heap limit. sumi also sets `GOMAXPROCS=2` and `GOGC=50` |

## `sumi [dir]`: the workbench

Serves `dir` (default `.`) on `127.0.0.1` at a random port and opens the
host browser at a one-time URL. The URL's token becomes an HttpOnly,
SameSite=Strict cookie, and the browser is sent on to `/`. To get back in,
reload the page or open the printed URL again. With `-no-open`, sumi only
prints the URL.

**Panes:** a tree, an editor, a preview, and a Network pane you can fold
away. Drag the splitters to resize them.

- **Tree:** folders first, then files. You can make new files and folders,
  rename them, and trash them. Trash moves an item to
  `.sumi-trash/<time>-<name>`; nothing is ever deleted.
- **Editor:**
  - **Ctrl-S** (Cmd-S) saves.
  - **Tab** and **Shift-Tab** indent and outdent the selected lines.
  - **Ctrl-Shift-F** searches every file's content.
  - CRLF line endings survive a save.
  - Go files are gofmt'd when saved.
  - A save sends the version you opened. If the file changed on disk since,
    a conflict bar offers reload, overwrite or diff.
  - Files over 4 MiB open read-only. Binary files show a hex view.
- **Preview:**
  - Markdown, HTML, CSS and JavaScript run on a second origin, which is
    read-only (GET and HEAD) and sandboxed.
  - A page reloads when any file it loaded changes.
  - ES modules and `fetch` work against the tree.
  - The console bridge, which is opt-in, copies `console.*` into the UI.
- **Tag line:** Acme-style. Type a command (below) and press Enter, or
  double-click a word. The same commands work from the shell with
  `sumi ctl`.
- **Network pane:** `Sim` estimates, the page-load estimate for the
  previewed page (from the files it actually loaded), and shaped tunnels
  that compare the estimate with a measured load. Charts come from
  go-echarts with an embedded `echarts.min.js`; no CDN is ever used.

## `sumi serve [-addr A] [-spa] [dir]`

A static web server for `dir` (default `.`). It is read-only and serves
only GET and HEAD, with fixed timeouts.

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:8080` | where to listen. Any address beyond loopback exposes the tree to the network, so give one only when you mean to |
| `-spa` | off | serve `index.html` for unknown paths, for single-page apps |

## `sumi tui [-autosave] [dir]`

The terminal face, for any terminal and over ssh. It shows the tree, an
editor, and Markdown and HTML previews rendered as text. It needs a
terminal on both stdin and stdout.

| Key | Action |
|---|---|
| arrows, PgUp, PgDn, Home, End | move |
| Ctrl-A, Ctrl-E | start and end of the line |
| Enter or → (in the tree) | open the file, or expand the folder |
| Ctrl-S | save |
| Ctrl-Z, Ctrl-Y | undo, redo |
| Ctrl-D | delete the character under the cursor |
| Ctrl-P | show or hide the preview (Markdown and HTML) |
| Ctrl-B | show or hide the tree |
| Ctrl-W | move to the next pane |
| Ctrl-Q, Ctrl-C | quit; with unsaved changes, press it again to discard them |

`-autosave` saves 2 s after you stop typing. If a save fails, it retries
with backoff for up to 5 minutes, and the status line says so. Large files
are edited through a memory map, without being read whole.

## `sumi glass [flags] [file|dir]` (sumi-glass binaries)

A reader with its own HTML and CSS engine and no JavaScript. It shows
Markdown, HTML and directory listings with the Go fonts, and needs no
browser.

| Flag | Default | Meaning |
|---|---|---|
| `-backend` | `auto` | `wayland`, `x11`, `fb` (the Linux framebuffer console), `draw` (Plan 9's rio), `gdi` (Windows), or `headless` (draws nowhere; keys come from stdin; used by the CI gates) |
| `-size WxH` | `1024x768` | window size, for wayland, x11, gdi and headless |
| `-fb N` | 0 | for `-backend fb`, use `/dev/fbN` |
| `-licenses` | | print the embedded fonts' license and exit |

How `auto` chooses: `gdi` on Windows and `draw` on Plan 9. Elsewhere it
tries Wayland if `WAYLAND_DISPLAY` is set, then X11 if `DISPLAY` is set,
and the framebuffer otherwise. If Wayland fails while `DISPLAY` is set,
glass says why and uses X11.

| Key | Action |
|---|---|
| j, k, ↓, ↑ | scroll a line's worth |
| Space, PgDn, PgUp | scroll a page |
| Ctrl-D, Ctrl-U | scroll half a page |
| g, G, Home, End | top, bottom |
| Tab, Shift-Tab | move to the next or previous link |
| Enter | follow the focused link |
| Esc | drop the link focus |
| Backspace, ← | back |
| r | reload |
| q, Ctrl-Q, Ctrl-C | quit |

Mouse clicks follow links, and the wheel scrolls.

**Not yet supported:**
- CJK and other characters outside the Go fonts show as a box.
- `#anchor` links are not followed.
- On Wayland, keys outside ASCII and Latin-1 type nothing.
- There is no HiDPI scaling.

## `sumi ctl [-json] [-pid N] <command> [args…]`

Sends a command to a running workbench: the one whose tree holds the
current directory, unless `-pid` names another. `sumi ctl -` reads one
command per line from stdin.

| Flag | Meaning |
|---|---|
| `-list` | list the running instances: pid, address, tree |
| `-pid N` | the instance to talk to, when several run |
| `-json` | structured output, for scripts |

Commands are matched without regard to case. `open` is an alias for `Get`,
and `save` for `Put`. Arguments may be Go-quoted, so paths with spaces
work.

| Command | Does |
|---|---|
| `Get [file]` | open a file in the editor, or reload the open one |
| `Put` | save the open file |
| `Preview [file]` | show a file in the preview pane |
| `Del [path]` | move a path (or the open file) to `.sumi-trash` |
| `New path` | create an empty file, or a folder if the path ends in `/` |
| `Look text` | list the paths that contain the text (case ignored) |
| `Rename [from] to` | move a file or folder |
| `Mem` | memory and runtime figures |
| `Sim [sim flags]` | estimate a transfer, as `sumi sim` does |
| `Tunnel` | open the Network pane |
| `Exit` | stop sumi |
| `Help` | list the commands |

With `-exec`, any other word runs as a shell command in the open file's
directory.

## `sumi sim [flags]`

Estimates a transfer over a modeled link. The estimate runs on a fake clock
inside a `testing/synctest` bubble, so it finishes in milliseconds and
gives the same answer every time for the same seed. The report also shows
what the estimate itself cost on your machine.

| Flag | Default | Meaning |
|---|---|---|
| `-mbit` | 10 | bottleneck rate in Mbit/s each way; 0 means unlimited |
| `-latency` | 50ms | one-way latency |
| `-window` | 256 | per-connection window, in KiB |
| `-clients` | 1 | clients sharing the link at once |
| `-mib` | 10 | MiB per client |
| `-jitter` | 0 | up to this much extra one-way delay per frame, at random |
| `-loss` | 0 | percent of frames lost and sent again |
| `-seed` | 1 | seeds jitter and loss |
| `-hop spec` | | another link toward the server; repeatable. A spec is `mbit=N,latency=D[,window=KiB][,jitter=D][,loss=%]` |

```
$ sumi sim -mbit 4 -latency 80ms -clients 8 -mib 2
link      4 Mbit/s · 80ms one-way · window 256 KiB · 8 client(s) × 2 MiB
estimate  33.717s until the last client finished
clients   first 33.487s · median 33.618s · last 33.717s
moved     16.0 MiB
cost      real 9ms · cpu 10ms · alloc 1.1 MiB · peak RSS 12.4 MiB
```

A build made with `SYNCTEST=0` has no bubbles. There, `sim` exits 1 and
says that the binary was built without `GOEXPERIMENT=synctest`.

## `sumi tunnel -to host:port [flags]`

Forwards real TCP from `-listen` (default `127.0.0.1:9000`) to `-to`,
through the same link model as `sim` on the wall clock. It takes `-mbit`,
`-latency` and `-window`, and prints the bytes moved each way every 2 s. It
forwards only to `-to`, so it can't be used as an open relay.

## `sumi version`

Prints the version, whether synctest is built in, and whether glass is:
`sumi v1.0.0 synctest=true glass=false`.
