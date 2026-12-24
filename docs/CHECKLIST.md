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

- [ ] Change the open file on disk (`echo x >> file`), then save in the browser: the conflict bar appears and nothing is written.
- [ ] **diff** shows disk (−) against editor (+). **overwrite** saves over the disk version. **reload** drops the edits and loads the disk version.

## Security spot checks

- [ ] `curl -X PUT` with the cookie but without `X-Sumi` gets 403.
- [ ] The page loads with no CSP errors in the console, and no request leaves 127.0.0.1 (check the network tab).

## Runs

| Browser | Version | OS | Date | Result |
|---|---|---|---|---|
