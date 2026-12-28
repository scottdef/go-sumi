# Cheat sheet

The everyday commands and keys on one page. The [advanced cheat sheet](cheatsheet-advanced.md) covers scripting, link models, builds and budgets; the [manual](../MANUAL.md) has everything.

## Start

| Command | Does |
|---|---|
| `sumi` | workbench on the current directory, in your browser |
| `sumi ~/notes` | workbench on `~/notes` |
| `sumi -no-open ~/notes` | print the URL, don't launch a browser |
| `sumi -ro ~/notes` | read-only: refuse every write |
| `sumi tui ~/notes` | the same tree in a terminal |
| `sumi glass README.md` | read a document with no browser (sumi-glass) |
| `sumi serve ./site` | read-only static site on `127.0.0.1:8080` |
| `sumi serve -spa ./app` | the same, with `index.html` for unknown paths |
| `sumi sim -mbit 4 -latency 80ms` | estimate a 10 MiB download over that link |
| `sumi version` | version, and whether synctest and glass are built in |
| `sumi -h`, `sumi <command> -h` | flags |

Global flags (`-ro`, `-no-open`, `-exec`, `-mem`) go before the subcommand: `sumi -ro tui ~/notes`.

## Workbench keys

| Key | Does |
|---|---|
| **Ctrl-S** / **Cmd-S** | save |
| **Tab**, **Shift-Tab** | indent, outdent the selected lines |
| **Ctrl-Shift-F** | search every file for a regexp; hits go to +Errors |
| **Enter** in the tag line | run the line |
| double-click a tag word | run that word |
| click `path:line` in +Errors | open the file at that line |

## Tag line and `sumi ctl`

| Command | Does |
|---|---|
| `Get file` | open a file (`open` works too) |
| `Get` | reload the open file |
| `Put` | save (`save` works too) |
| `Preview file` | show a file in the preview |
| `New notes/` · `New notes/a.md` | make a folder · an empty file |
| `Rename old new` | move a file or folder |
| `Del path` | move it to `.sumi-trash/` |
| `Look text` | paths whose name contains the text |
| `Mem` | memory figures |
| `Sim -mbit 20 -latency 40ms` | estimate, as `sumi sim` |
| `Tunnel` | open the Network pane |
| `Exit` | stop sumi |
| `Help` | list the commands |

From a shell anywhere inside the tree: `sumi ctl Get README.md`. Paths are relative to the top of the tree. Several workbenches running: `sumi ctl -list`, then `sumi ctl -pid N …`.

## Terminal keys (`sumi tui`)

| Key | Does |
|---|---|
| arrows, **PgUp**, **PgDn**, **Home**, **End** | move |
| **Ctrl-A**, **Ctrl-E** | start, end of line |
| **Enter** / **→** in the tree | open file, expand folder |
| **Ctrl-S** | save |
| **Ctrl-Z**, **Ctrl-Y** | undo, redo |
| **Ctrl-D** | delete the character under the cursor |
| **Ctrl-P** | preview on or off |
| **Ctrl-B** | tree on or off |
| **Ctrl-W** | next pane |
| **Ctrl-Q**, **Ctrl-C** | quit; twice to discard unsaved changes |

`sumi tui -autosave` saves 2 s after you stop typing.

## Glass keys (`sumi glass`)

| Key | Does |
|---|---|
| **j** / **k**, **↓** / **↑** | scroll a line |
| **Space**, **PgDn**, **PgUp** | scroll a page |
| **Ctrl-D**, **Ctrl-U** | half a page |
| **g**, **G**, **Home**, **End** | top, bottom |
| **Tab**, **Shift-Tab** | next, previous link |
| **Enter** | follow the link |
| **Backspace**, **←** | back |
| **r** | reload |
| **q** | quit |

## Network

| Command | Does |
|---|---|
| `sumi sim` | 10 MiB over 10 Mbit/s, 50 ms one-way |
| `sumi sim -clients 8 -mib 2` | eight clients sharing the link |
| `sumi sim -window 4096` | a bigger window, for long fat links |
| `sumi sim -jitter 10ms -loss 1 -seed 7` | jitter and loss, repeatable by seed |
| `sumi sim -hop mbit=20,latency=15ms` | add a link toward the server |
| `sumi tunnel -to 127.0.0.1:8080 -mbit 1.6 -latency 150ms` | real TCP on `127.0.0.1:9000`, shaped like 3G |

Presets in the Network pane: **LAN** 1000 Mbit/s, 1 ms · **Wi-Fi** 50 Mbit/s, 5 ms · **4G** 20 Mbit/s, 40 ms · **3G** 1.6 Mbit/s, 150 ms.

## Docker

| Command | Does |
|---|---|
| `docker build -f docs/examples/Dockerfile -t sumi .` | build the 11 MiB image |
| `docker run --rm sumi sim -mbit 4 -latency 80ms` | estimate |
| `docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD:/work:ro" sumi` | serve the current folder |
| `docker run --rm -it --user "$(id -u):$(id -g)" -v "$PWD:/work" sumi tui /work` | edit in the terminal |
| `docker run --rm --network host --user "$(id -u):$(id -g)" -v "$PWD:/work" sumi -no-open /work` | the workbench (Linux) |

## Good to know

- Nothing is deleted: trash goes to `.sumi-trash/<time>-<name>` in the tree.
- sumi listens on 127.0.0.1 only, unless you give `serve -addr` or `tunnel -listen` another address.
- To get back into a workbench tab, reload it, or open the printed URL again.
- Exit codes: 0 ok, 1 failed while running, 2 usage error.
