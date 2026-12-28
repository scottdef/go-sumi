# Concepts

A handful of ideas explain almost everything sumi does. Each section here is short; [Architecture](architecture.md) shows how they fit together in the code.

## The tree

Every sumi command except `sim` and `tunnel` works on one directory: the **tree**. `sumi ~/notes` makes `~/notes` the tree; with no argument it is the current directory.

Nothing outside the tree can be read or written. Every file operation goes through Go's `os.Root`, which refuses `..`, absolute paths, and symlinks that lead outside. sumi also refuses a backslash in a path, which Windows would treat as a separator. This holds for the editor, the preview, `sumi serve`, `sumi ctl`, the tui and glass alike.

Two names in a tree are sumi's own:

- **`.sumi-trash/`** is where deleted files go. Trash moves an item to `.sumi-trash/<time>-<name>`; sumi never erases anything. Empty it yourself when you want the space back.
- **`.<name>.sumi~`** is the temporary file a save writes before it renames it over the real one. You only see one if sumi is stopped in the middle of a save.

## Faces

sumi has three front ends over the same tree, chosen by the command:

| | Workbench | Terminal | Glass |
|---|---|---|---|
| Command | `sumi [dir]` | `sumi tui [dir]` | `sumi glass [path]` |
| Needs | a browser | a terminal | a display: Wayland, X11, framebuffer, rio or GDI |
| Edits | ✓ | ✓ | read-only |
| Runs JavaScript | ✓ (the browser does) | | |
| Previews | Markdown, HTML, CSS, JS | Markdown and HTML as text | Markdown, HTML and CSS, drawn |

The workbench treats the browser as a display device, the way Acme treats `/dev/draw`: sumi serves the files and the UI, and the browser draws them. The terminal face and glass exist for machines where that isn't possible.

## Two origins

The workbench listens on two ports on 127.0.0.1, which the browser treats as two different origins:

- **The UI origin** serves the editor and the tree. It can read and write. Every request must carry the session cookie, and every write must also carry an `X-Sumi: 1` header.
- **The preview origin** serves the tree itself at `/`, so a page's relative links, `fetch` calls and ES-module imports work just as they would on a real site. It is read-only: GET and HEAD only.

The preview is shown in a sandboxed iframe. A page you preview runs with the preview origin's rights, not the UI's, so it can read the tree as a website would, but it can't save, rename or delete. It can't forge the `X-Sumi` header either: a browser sends that cross-origin only after a CORS preflight, and sumi never answers one.

## Session

When the workbench starts, it prints a one-time URL such as `http://127.0.0.1:38381/?t=PNEZ…`. Opening it trades the token for a cookie named `sumi_<port>` (HttpOnly, SameSite=Strict) and redirects to `/`, so the token leaves the address bar and the history. To get back in, reload the page or open the printed URL again.

Every request must also name the exact address sumi bound, such as `Host: 127.0.0.1:38381`. That defeats DNS rebinding: a hostile site can't point a name of its own at 127.0.0.1 and talk to sumi.

## Saves and conflicts

A save streams the editor's text into a temporary file inside the tree, flushes it to disk, then renames it over the original. A crash leaves either the old file or the new one, never half of each. Memory stays flat at any file size.

Each save also sends the version the editor opened, as an ETag. If the file changed on disk in the meantime, because another program or another sumi wrote it, the save is refused and a conflict bar offers **reload**, **overwrite** or **diff**.

## Live reload and the loaded set

The preview origin records every path each page loads: the HTML, its stylesheets, scripts, modules, images, and whatever it fetches. A file watcher (inotify on Linux, kqueue on macOS and the BSDs, `ReadDirectoryChangesW` on Windows, a 1 s poll on Plan 9) reports changes, which are batched for 50 ms and pushed to the browser. When any path in a page's loaded set changes, the page reloads.

The same loaded set feeds the Network pane's page-load estimate: sumi knows exactly which files the page needed.

## Commands are text

The workbench has an Acme-style **tag line** above the editor. Type a command and press Enter, or double-click a word. The same commands reach a running workbench from any shell through **`sumi ctl`**:

```sh
sumi ctl Get notes/today.md
sumi ctl Look today
```

`Get`, `Put`, `Preview`, `Del`, `New`, `Look`, `Rename`, `Mem`, `Sim`, `Tunnel`, `Exit` and `Help` are built in. Started with `-exec`, sumi also runs any other line as a shell command, so a tag line can hold `go test ./...` or `make`.

Each running workbench publishes its address in a file, mode 0600, under `$XDG_RUNTIME_DIR/sumi/` (or your cache folder's `sumi/run/`). `sumi ctl` picks the workbench whose tree holds the current directory, or the one `-pid` names.

All output is plain text by default, in the Acme and Plan 9 tradition. `-json` gives structured output for scripts.

## The fake clock

Go 1.24 has an experiment, `GOEXPERIMENT=synctest`, that runs a group of goroutines in a **bubble** with a fake clock. The clock stands still while any goroutine in the bubble is working, and jumps straight to the next timer when all of them are blocked. A goroutine that sleeps for an hour costs nothing.

sumi uses bubbles in the product, not just in its tests. `sumi sim` starts the real `net/http` server and client inside a bubble, connects them through an in-memory network that sleeps to model the link, and reads the fake clock when the last byte arrives. Because no real time passes and no real network is touched:

- a 34-second transfer is estimated in about 9 ms;
- the same inputs and seed give the same answer, to the microsecond, on every machine;
- the estimate can't reach the network, by construction.

The report also says what the estimate cost on the real machine: wall time, CPU time, bytes allocated and peak memory. Compute takes no time on the fake clock, so CPU is measured, never simulated.

The experiment is why sumi pins Go 1.24.13. A binary built without it (`SYNCTEST=0`) works, but `sim` and the Network pane's estimates are unavailable. `sumi version` says which you have: `synctest=true` or `synctest=false`.

## The link model

One model serves both `sim`, on the fake clock, and `tunnel`, on the wall clock with real TCP:

- **latency**: one-way propagation delay;
- **rate**: a bottleneck in each direction, shared first come, first served by every connection through the same link;
- **window**: how many bytes a connection may have unacknowledged, per direction.

A byte waits for a window slot, occupies the wire for its serialization time, arrives one latency later, and its acknowledgement frees the slot one more latency after that. So a connection moves at the lower of the bottleneck rate and window ÷ round-trip time.

On top of that, `sim` can chain **hops** (client → Wi-Fi → WAN → server), add **jitter** and **loss** from a seeded random source, and run many **clients** at once. What it leaves out: TCP slow start, congestion control and HTTP/2. A lost frame costs a resend and a round trip, but no window cut. Every estimate is transfer time only, and [estimate vs. measure](network.md#estimate-vs-measure) exists to show how close it gets.

## Budgets

sumi is built to a ceiling of 32 MiB of disk and memory, and CI fails at half of it:

| | Gate | sumi 1.0, linux/amd64 |
|---|---|---|
| sumi binary | ≤ 16 MiB | 10.9 MiB |
| sumi-glass binary | ≤ 20 MiB | 13.1 MiB |
| workbench idle / peak memory | ≤ 12 / 24 MiB | 8–10 / 15 MiB |
| tui idle / peak | ≤ 12 / 24 MiB | about 8 / 12 MiB |
| glass idle / peak | ≤ 18 / 24 MiB | about 14 / 18 MiB |
| idle CPU | ≤ 1 tick in 10 s | 0 |

At start, sumi sets `GOMAXPROCS=2`, a 20 MiB soft heap limit (change it with `-mem`) and `GOGC=50`. Each of the `GOMAXPROCS`, `GOMEMLIMIT` and `GOGC` environment variables wins over sumi's setting when you set it. Files are streamed, never read whole to serve or save them, and the simulator refuses any run whose windows could hold more than 16 MiB in flight.
