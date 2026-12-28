# Glass

`sumi glass [file|dir]` reads Markdown, HTML and plain text with sumi's own renderer: an HTML parser, a CSS cascade, block and inline layout, and a TrueType rasterizer drawing the Go fonts. It needs no browser, and it speaks each display's protocol itself: Wayland, X11, the Linux framebuffer console, Plan 9's rio, and Windows GDI. There is no JavaScript.

Glass is in the `sumi-glass-*` binaries only. Plain `sumi` prints a note pointing to sumi-glass and exits 1. `sumi version` says which you have: `glass=true`.

```sh
sumi glass README.md                  # one document
sumi glass docs/                      # a folder: its index.html, index.md or README.md, else a listing
sumi glass -size 1280x800 PLAN.md     # window size
sumi glass -backend fb -fb 1 notes/   # the Linux console on /dev/fb1
sumi glass -licenses                  # the embedded fonts' license
```

![sumi glass showing the sumi manual in an X11 window](../assets/img/glass-manual.png)

*Glass on X11, showing `docs/MANUAL.md`: headings, a table, code spans, and the status bar with its keys and the scroll position.*

## What it shows

- **Markdown** is rendered as HTML (CommonMark plus GFM tables, task lists and strikethrough) with highlighted code blocks.
- **HTML** is laid out with its own stylesheets, loaded from the tree.
- **Images** referenced by a page are drawn in place; an image opened directly gets a page of its own.
- **Other text** shows as a highlighted, wrapped `<pre>`. Binary files are refused.
- **A folder** opens its `index.html`, `index.md` or `README.md`; if it has none, a listing, with dotfiles hidden, up to 2,000 entries.

![sumi glass listing a folder](../assets/img/glass-listing.png)

*A folder with no index: a listing of links.*

Documents are read up to 4 MiB. Glass watches what it shows: when the page or one of its stylesheets changes on disk, it reloads and keeps your place. Edit in the tui or any editor, and read the result in glass.

### No JavaScript, on purpose

The same `index.html` as in the [workbench](workbench.md) example, in glass. Its modules never run, so the placeholder text stays:

![sumi glass showing index.html with the text "The modules did not run."](../assets/img/glass-no-js.png)

*Glass draws HTML and CSS only. For a page that needs its scripts, use the workbench.*

## Keys and mouse

| Key | Action |
|---|---|
| **j**, **k**, **↓**, **↑** | scroll a line's worth |
| **Space**, **PgDn**, **PgUp** | scroll a page |
| **Ctrl-D**, **Ctrl-U** | scroll half a page |
| **g**, **G**, **Home**, **End** | top, bottom |
| **Tab**, **Shift-Tab** | focus the next or previous link |
| **Enter** | follow the focused link |
| **Esc** | drop the link focus |
| **Backspace**, **←** | back |
| **r** | reload |
| **q**, **Ctrl-Q**, **Ctrl-C** | quit |

A click follows a link, and the wheel scrolls. History keeps 100 places, each with its scroll position. A link that would leave the tree, such as `https://…`, `//host/…` or a path that climbs out, is shown in the status bar and never opened.

## Backends

`-backend auto`, the default, chooses:

1. **gdi** on Windows, **draw** on Plan 9;
2. elsewhere, **wayland** if `WAYLAND_DISPLAY` is set, then **x11** if `DISPLAY` is set;
3. otherwise **fb**, the Linux framebuffer console.

If Wayland fails while `DISPLAY` is also set, glass says why and falls back to X11.

| Backend | Draws on | Notes |
|---|---|---|
| `wayland` | a Wayland compositor, through `wl_shm` and xdg-shell | GNOME draws no title bar for it; keys outside ASCII and Latin-1 type nothing |
| `x11` | an X server, core protocol, over a unix socket or TCP | reads the cookie from `$XAUTHORITY` or `~/.Xauthority`; the window title follows the page |
| `fb` | `/dev/fbN` on a Linux text console | needs read and write access to the device: usually membership of the `video` group. Keys come from the console |
| `draw` | a Plan 9 rio window, through `/dev/draw` | mouse from `/dev/mouse`, keys from `/dev/cons` |
| `gdi` | a Win32 window | painted with `SetDIBitsToDevice` |
| `headless` | nowhere | paints every frame and drops it; keys from stdin. CI's memory gates use it |

`-size WxH` (default `1024x768`) sets the window for wayland, x11, gdi and headless. A framebuffer is always its full size; `-fb N` picks `/dev/fbN`.

## Recipes

**Read the docs on a machine with no browser.** This guide is plain Markdown, so glass can read it from a clone:

```sh
sumi glass docs/          # opens docs/index.md; Tab to a link, Enter to follow it
```

**A text console.** Switch to a virtual console (Ctrl-Alt-F3), log in, and:

```sh
sudo usermod -aG video "$USER"     # once, then log in again
sumi glass -backend fb ~/notes
```

**From a container.** Hand the container the X socket and a cookie that works under any hostname (the container has its own), and run as your own user so it can read the cookie:

```sh
touch /tmp/.docker.xauth
xauth nlist "$DISPLAY" | sed -e 's/^..../ffff/' | xauth -f /tmp/.docker.xauth nmerge -
docker run --rm --user "$(id -u):$(id -g)" \
  -e DISPLAY -e XAUTHORITY=/xauth -v /tmp/.docker.xauth:/xauth:ro \
  -v /tmp/.X11-unix:/tmp/.X11-unix -v "$PWD:/work:ro" \
  sumi-glass glass /work
```

Without the cookie, the X server refuses, and glass says so: `sumi glass: x11: the server refused the connection: No protocol specified`. See [Docker](docker.md) for building the `sumi-glass` image.

**Check a page renders without a display.** The headless backend reads keys from stdin, so a script can open a page, page through it and quit:

```sh
printf '   q' | sumi glass -backend headless -size 800x600 docs/MANUAL.md && echo rendered
```

## Limits

- Characters outside the Go fonts, such as CJK, show as a box. That includes 墨 in sumi's own name.
- `#anchor` links are not followed yet.
- There is no HiDPI scaling.
- On Wayland, keys outside ASCII and Latin-1 type nothing.
- Glass draws the subset of HTML and CSS that documents use. It is a reader, not a browser: no forms, no scripts, no network.

Glass idles at about 14 MiB and peaks at about 18 MiB while paging through a long document, under CI gates of 18 and 24 MiB.
