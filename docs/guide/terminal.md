# Terminal

`sumi tui [dir]` is the same tree in any terminal: a file tree, an editor with undo, and Markdown and HTML previews drawn as text. It needs no browser and no server, so it suits a headless machine, a container, or a session over ssh.

```sh
sumi tui                    # the current directory
sumi tui ~/notes
sumi tui -autosave ~/notes  # save 2 s after you stop typing
sumi -ro tui /etc           # look, never write
ssh -t host sumi tui ~/notes
```

The tui needs a terminal on both stdin and stdout. It sets raw mode with the system's own calls, without starting `stty`, and always restores the terminal: when it exits, when it panics, and when it gets a termination signal.

## The screen

Real screens, captured from `sumi tui` in a 100-column terminal. The tree is on the left, the editor in the middle, and, for Markdown and HTML, a text preview on the right:

```text
/                   │  1 # Demo site                        │ Demo site
  lib/              │  2                                    │
• README.md         │  3 `index.html` runs an ES-module imp›│ index.html runs an ES-module import
  index.html        │  4 preview run it and reload when any›│ chain; open it in sumi to see the
  main.js           │  5                                    │ preview run it and reload when any of
  style.css         │  6 - [x] modules                      │ its files changes.
                    │  7 - [x] live reload                  │
                    │  8 - [ ] your page here               │ • [x] modules
                    │  9                                    │ • [x] live reload
                    │ 10 ```js                              │ • [ ] your page here
                    │ 11 import { greet } from './lib/greet›│
                    │ 12 ```                                │   import { greet } from './lib/greet.j
                    │ 13                                    │   s';
                    │                                       │
 README.md                                                                              Ln 1, Col 1
```

A line too long for the editor ends in `›`; the cursor scrolls it sideways. The preview wraps instead. The bottom line is the status line: the file, a message, and the cursor's line and column. When nothing is open, it lists the keys:

```text
 sumi  Enter opens · ^S save · ^Z undo · ^Y redo · ^P preview · ^B tree · ^W pane · ^Q quit
```

An HTML file previews as its text, with headings, paragraphs and lists kept, and no scripts run:

```text
/                   │  1 <!doctype html>                    │ ES modules in the preview
  lib/              │  2 <html lang="en">                   │
  README.md         │  3 <head>                             │ The modules did not run.
• index.html        │  4 <meta charset="utf-8">             │
  main.js           │  5 <title>sumi ES-module demo</title> │ Edit lib/greet.js or style.css in
  style.css         │  6 <link rel="stylesheet" href="style›│ sumi: the page reloads, because it
                    │  7 <script type="module" src="main.js›│ loaded them.
                    │  8 </head>                            │
 index.html                                                                             Ln 1, Col 1
```

**Ctrl-B** hides the tree, which gives the editor and the preview the whole width:

```text
  1 # Demo site                                   │ Demo site
  2                                               │
  3 `index.html` runs an ES-module import chain; ›│ index.html runs an ES-module import chain; open
  4 preview run it and reload when any of its fil›│ it in sumi to see the preview run it and reload
  5                                               │ when any of its files changes.
  6 - [x] modules                                 │
  7 - [x] live reload                             │ • [x] modules
  8 - [ ] your page here                          │ • [x] live reload
 README.md                                                                              Ln 1, Col 1
```

The preview opens by itself when the terminal is at least 100 columns wide; in a narrower one, **Ctrl-P** shows it. For a file that isn't Markdown or HTML, **Ctrl-P** only says *preview is for Markdown and HTML files*.

## Keys

| Key | Action |
|---|---|
| arrows, **PgUp**, **PgDn**, **Home**, **End** | move |
| **Ctrl-A**, **Ctrl-E** | start, end of the line |
| **Enter** or **→** in the tree | open the file, or expand the folder |
| **Ctrl-S** | save |
| **Ctrl-Z**, **Ctrl-Y** | undo, redo |
| **Ctrl-D** | delete the character under the cursor |
| **Ctrl-P** | show or hide the preview |
| **Ctrl-B** | show or hide the tree |
| **Ctrl-W** | move to the next pane |
| **Ctrl-Q**, **Ctrl-C** | quit; with unsaved changes, press it again to discard them |

A save reports what it wrote: ` README.md  saved README.md, 247 bytes`.

## Autosave

`sumi tui -autosave` saves 2 seconds after you stop typing. If a save fails, because the disk is full, the file system went read-only, or a network mount dropped, it retries with backoff, starting at 1 second and doubling up to 30 seconds between tries, for up to 5 minutes, and the status line says so. Your edits stay in the buffer the whole time. The schedule is tested exactly on the fake clock, like every timer in sumi.

## Large files

The editor's buffer is a piece table over the original file, which is memory-mapped rather than read in. Opening a large log costs little memory, and an edit records only what changed. Saves stream, and are atomic like the workbench's: a temporary file beside the original, flushed, then renamed over it.

## Recipes

**On a server, over ssh.** sumi is one static binary: copy it over and run it. `-t` gives ssh a terminal.

```sh
scp sumi-linux-arm64 pi@garden:bin/sumi
ssh -t pi@garden bin/sumi tui /srv/notes
```

**Read-only inspection.** `sumi -ro tui /var/www` opens everything and refuses every save.

**In a container.** Give Docker a terminal and your user id, so files you save keep your ownership:

```sh
docker run --rm -it --user "$(id -u):$(id -g)" -v "$PWD:/work" sumi tui /work
```

See [Docker](docker.md) for the image.

**Plan 9.** The tui puts the console into raw mode through `/dev/consctl`.

**Memory.** The tui idles at about 8 MiB and stays under 12 MiB in CI's scripted session, with no CPU used while idle.
