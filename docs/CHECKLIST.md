# Browser checklist

Run once per release in each browser (P1 gate: at least two). Start with
`sumi -no-open <dir>` on a scratch copy of a real project and open the printed URL.
Record the browser, its version, the OS and the date at the bottom.

## Startup and session

- [ ] The launch URL loads the workbench, and the address bar ends up at `/`, without the token.
- [ ] Reloading the page keeps the session. Pasting the launch URL again also works.
- [ ] The same URL with the token changed gets "forbidden".
- [ ] A second sumi on another port works in another tab, and each tab keeps its own session.

## Tree

- [ ] The root lists folders first, then files, and each group is sorted.
- [ ] Clicking a folder expands it on first use and collapses it on the next click.
- [ ] A symlink to a folder expands. A symlink to a file opens it.
- [ ] Names with spaces, Unicode and a leading dot show correctly.
- [ ] New file, New folder, Rename and Trash work on the selected item. The tree refreshes and the open file follows a rename.
- [ ] Trash moves the item to `.sumi-trash/<time>-<name>`. Nothing is deleted.

## Editor

- [ ] Opening a text file shows it with line numbers, and the gutter stays aligned while scrolling a long file.
- [ ] Tab inserts a tab. Tab on a selection indents every line, and Shift-Tab outdents it.
- [ ] Ctrl-S (Cmd-S on macOS) saves, the ● marker goes away, and the browser's own Save dialog does not open.
- [ ] Closing or reloading the tab with unsaved changes asks first.
- [ ] A file with CRLF line endings keeps CRLF after a save (check with `file` or `od -c`).
- [ ] A file over 4 MiB opens read-only with a notice.
- [ ] A binary file (a PNG, say) shows the hex view of the first 64 KiB, read-only.

## Conflicts

- [ ] With unsaved edits, change the open file on disk (`echo x >> file`): the conflict bar appears within about a second, and saving writes nothing.
- [ ] Without unsaved edits, the same change simply reloads the editor ("changed on disk"), keeping the scroll position.
- [ ] **diff** shows disk (−) against editor (+). **overwrite** saves over the disk version. **reload** drops the edits and loads the disk version.

## Preview (P2)

Run sumi on a copy of `testdata/site/` for these.

- [ ] Opening `index.html` shows it in the preview pane, and the line "Hello, sumi: three modules ran." proves the ES-module chain ran.
- [ ] Editing `lib/words.js` (two imports deep) or `style.css`, in sumi or in another editor, reloads the preview within about 100 ms of the save.
- [ ] Opening `README.md` shows it rendered: task boxes, a highlighted code block, and dark colours when the OS is in dark mode.
- [ ] In a long Markdown file, scrolling the editor scrolls the preview to the same section.
- [ ] Opening a `.css` or `.js` file keeps the last page in the preview.
- [ ] The editor pane resizes with its corner handle, and **open ↗** opens the preview in its own tab.
- [ ] Saving a badly formatted `.go` file reformats it ("saved and gofmt'd"); a `.go` file that doesn't parse is saved as typed.
- [ ] Ticking **console** in the preview bar reloads the page with the bridge: its `console.log`/`warn`/`error`, uncaught errors and unhandled rejections appear in +Errors. Unticked, nothing is forwarded and the page is served byte for byte.
- [ ] Ctrl-Shift-F searches the tree; clicking a `path:line` hit (or a `file.go:12:` line from an `-exec` build) opens the file there.
- [ ] The tag line: double-click **Mem**; select `Look readme` and press Enter; `sumi ctl open <file>` from a terminal opens it in the page.
- [ ] **Network** (below the panes) opens the Network pane. Pick 3G, Estimate: the report matches `sumi sim -mbit 1.6 -latency 150ms` in a terminal, and the throughput chart draws.
- [ ] Start a tunnel (4G, to the preview address); `curl -H 'Host: <preview>' http://127.0.0.1:<port>/somefile` moves the live meters and the chart; Stop ends it. `sumi ctl Tunnel` opens the pane.
- [ ] Preview `testdata/site/index.html`, then **Estimate page load** in the Network pane: four rows, LAN fastest and 3G slowest, labeled transfer time only.
- [ ] **Estimate vs. measure** (Network pane, with a page in the preview) fills a table of estimate, measured and difference for the four profiles in about 10 s; differences within about 10%.
- [ ] With the browser's network tools open, the Network pane and `/chart/sim` fetch nothing from outside 127.0.0.1.
- [ ] In the preview's own console (pick the iframe's context), `parent.document` throws SecurityError, and `fetch(<UI origin>/api/ls)` fails.

## Security spot checks

- [ ] `curl -X PUT` with the cookie but without `X-Sumi` gets 403.
- [ ] The page loads with no CSP errors in the console, and no request leaves 127.0.0.1 (check the network tab).

## Runs

| Browser | Version | OS | Date | Result |
|---|---|---|---|---|
