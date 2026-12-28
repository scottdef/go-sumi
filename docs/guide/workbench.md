# Workbench

`sumi [dir]` serves a tree to your browser as a workbench: a file tree, an editor, a live preview and a Network pane, on 127.0.0.1 only.

```sh
sumi ~/site              # open ~/site, launch the browser
sumi                     # the current directory
sumi -no-open ~/site     # print the URL, don't launch a browser
sumi -ro ~/site          # read-only: every write is refused
sumi -exec ~/site        # tag lines may also run shell commands
```

```text
sumi v1.0.0: /home/me/site
preview: http://127.0.0.1:41841/
http://127.0.0.1:38381/?t=PNEZLVOQPSFFMD2ZJLTPCN3K3K
```

The last line is the one-time URL that sumi opens. Global flags go before the directory, or before a subcommand: `sumi -ro tui ~/notes`.

## The panes

![The workbench: tree, editor with main.js, the preview running index.html, and the Network pane open below](../assets/img/workbench-network.png)

*Tree on the left, editor in the middle, preview on the right, the Network pane unfolded below. Drag any splitter to resize.*

- **Tree.** Folders first, then files. The toolbar makes new files and folders, renames, and trashes. Trash moves the item to `.sumi-trash/<time>-<name>`; nothing is ever deleted.
- **Tag line.** The row of words above the editor: `Get Put Preview Look Del New Rename Mem Help`. Edit it freely. Type a command and press Enter, or double-click a word.
- **Editor.** A plain text area with a line gutter and highlighting.
- **Preview.** The open Markdown or HTML file, served from the read-only preview origin. **reload** reloads it, **open ↗** opens it in its own tab, and **console** turns on the console bridge.
- **Network.** Folded away at the bottom until you click it or run `Tunnel`. See [Network simulator](network.md).
- **Status line.** The open file, the last message, and the keys.

## Editing

| Key | Action |
|---|---|
| **Ctrl-S** (Cmd-S) | save |
| **Tab**, **Shift-Tab** | indent, outdent the selected lines |
| **Ctrl-Shift-F** | search every file's content for a regexp |

What happens when you save:

- **Atomic.** The text streams into a temporary file beside the original, which is flushed and renamed over it. A crash leaves the old file or the new one, never half.
- **Line endings kept.** A file with CRLF endings keeps them.
- **Go is formatted.** `.go` files are gofmt'd as they are saved.
- **Conflicts are caught.** The save sends the version you opened. If the file changed on disk since, because another program wrote it, a conflict bar offers **reload** (take the disk version), **overwrite** (keep yours) or **diff** (a line diff of disk against editor). A file that changes on disk while you have no unsaved edits simply reloads.

Large and binary files:

- Files over 4 MiB open read-only, showing their first 4 MiB.
- A file that isn't UTF-8 opens as a hex view of its first 64 KiB.

## Previewing

Open a Markdown or HTML file and the preview follows it.

- **Markdown** renders as CommonMark plus GFM tables, task lists and strikethrough, with highlighted code blocks.
- **HTML, CSS and JavaScript** run for real, in your browser. The tree is served at `/` of the preview origin, so relative links, `fetch('data.json')` and `import './lib/x.js'` all work.
- **Live reload.** The preview records every file a page loads. When any of them changes, the page reloads: edit a stylesheet or a module three imports deep and the page follows.

![index.html running its ES modules in the preview](../assets/img/workbench-modules.png)

*`index.html` imports `main.js`, which imports `lib/greet.js`, which imports `lib/words.js`. Saving any of the four reloads the page.*

### The console bridge

Tick **console** above the preview to copy the page's `console.log`, `info`, `warn`, `error` and `debug` calls, uncaught errors and unhandled promise rejections into the **+Errors** window, as text. It is off by default, it reloads the page when you turn it on, and it stops after 1,000 messages a page, so a page logging in a loop can't flood the UI.

### What a preview can't do

The preview origin is read-only: GET and HEAD only, with `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, `Cross-Origin-Resource-Policy: same-origin`, and `frame-ancestors` limited to the workbench. A page you preview runs in a sandboxed iframe on its own origin, so it can read the tree as any website could read its own files, but it can't save, rename or delete them, and other sites can't frame or embed them.

## Tag lines and +Errors

Commands are text, as in Acme. Run one from the tag line, from the shell with `sumi ctl`, or from a script.

| Command | Does |
|---|---|
| `Get [file]` | open a file in the editor, or reload the open one (alias: `open`) |
| `Put` | save the open file (alias: `save`) |
| `Preview [file]` | show a file in the preview pane |
| `Del [path]` | move a path, or the open file, to `.sumi-trash` |
| `New path` | create an empty file, or a folder if the path ends in `/` |
| `Look text` | list the paths whose name contains the text, ignoring case |
| `Rename [from] to` | move a file or folder; with one argument, the open file |
| `Mem` | memory and runtime figures |
| `Sim [sim flags]` | estimate a transfer, as `sumi sim` does |
| `Tunnel` | open the Network pane |
| `Exit` | stop sumi |
| `Help` | list the commands |

Commands are matched without regard to case, and arguments may be Go-quoted, so `Get "my notes.md"` works.

Output longer than "done" appears in **+Errors**, a window that opens under the editor. Click a line that starts with `path` or `path:line`, such as a search hit or a compiler error, and the editor opens that file at that line. **Ctrl-Shift-F** search results land there too.

### Running shell commands

Started as `sumi -exec`, sumi runs any tag-line word that isn't a built-in as a shell command (`sh -c` on Unix, `cmd /c` on Windows, `rc -c` on Plan 9), in the open file's folder. Its output goes to +Errors, so a tag line like this one makes a small IDE:

```text
Get Put Preview Look go test ./... go vet ./...
```

Select `go test ./...` and press Enter, and any `file.go:12: …` line in the result is one click from the code. Each command may run for 10 minutes and print 1 MiB. Without `-exec`, an unknown word is an error:

```text
?frob: unknown command frob (start sumi with -exec to run shell commands)
```

## Driving it with `sumi ctl`

`sumi ctl` sends commands to a running workbench: the one whose tree holds the current directory, unless `-pid` names another. Paths are always relative to the top of the tree, wherever in it you run `sumi ctl`. These are real outputs, from a shell inside the tree:

```sh
sumi ctl -list                       # every running workbench: pid, address, tree
sumi ctl New notes/                  # a folder: the path ends in /
sumi ctl New notes/todo.md
sumi ctl Rename notes/todo.md notes/later.md
sumi ctl Look later
sumi ctl Del notes/later.md
sumi ctl Preview README.md
```

```text
1961231 127.0.0.1:38381 /home/me/site
created notes/
created notes/todo.md
notes/todo.md → notes/later.md
notes/later.md
notes/later.md → .sumi-trash/1798436528548975176-later.md
http://127.0.0.1:41841/README.md?render
```

A failed command starts with `?` and makes `sumi ctl` exit 1. `New` doesn't create missing parent folders, so make them first:

```text
$ sumi ctl New drafts/idea.md
?new: drafts/.idea.md.sumi~: no such file or directory
```

For scripts, `-json` gives one object per command, and `-` reads one command per line from stdin:

```sh
sumi ctl -json Mem
printf 'Get README.md\nPreview README.md\n' | sumi ctl -
```

```text
[{"cmd":"Mem","ok":true,"out":"heap 521 KiB · private 1564 KiB · peak 8208 KiB · goroutines 10 · GOMAXPROCS 2\n"}]
open README.md
http://127.0.0.1:41841/README.md?render
```

With `-exec`, shell commands work through `sumi ctl` too. From the shell they run at the top of the tree; quote globs so that the workbench's shell expands them, not yours:

```sh
sumi -exec ~/site &
cd ~/site && sumi ctl grep -n export 'lib/*.js'
```

```text
lib/greet.js:3:export const greet = (name) => `${hello}, ${name}: three modules ran.`;
lib/words.js:1:export const hello = 'Hello';
```

## Recipes

**Write docs with a live preview.** `sumi ~/project/docs`, open the page, and keep the preview beside it. Links between Markdown files work in the preview, because the whole tree is served.

**Work on a static site.** Open `index.html` and edit its CSS and scripts: the page reloads on every save of anything it loaded. When it's done, `sumi serve -spa ./site` serves it read-only.

**Open a file from your editor or a script.** `sumi ctl Get path/to/file` from anywhere inside the tree. Add `-pid` when several workbenches run.

**Review without risk.** `sumi -ro ~/shared` shows everything and refuses every write, both in the UI and through `sumi ctl`:

```text
$ sumi ctl Del README.md
?Del: read-only: permission denied
```

**Use a different browser or machine.** `sumi -no-open` prints the URL; paste it into any browser on the same machine. sumi listens on 127.0.0.1 only. To reach it from another machine, forward the port over ssh, for example `ssh -L 38381:127.0.0.1:38381 -L 41841:127.0.0.1:41841 host`, and open the URL locally: the Host check sees the same address on both ends.
