# Quick start

Ten minutes from a fresh binary to a page that reloads as you type, a terminal editor, and a first network estimate. You need sumi on your PATH ([Installation](installation.md)) and any browser.

## 1. Make a small site

Any folder works. This one has a Markdown file and a page whose JavaScript imports two modules, so you can watch the preview run real code.

```sh
mkdir -p ~/sumi-demo/lib && cd ~/sumi-demo

cat > README.md <<'EOF'
# Demo site

- [x] modules
- [ ] your page here
EOF

cat > index.html <<'EOF'
<!doctype html>
<title>sumi demo</title>
<h1>ES modules in the preview</h1>
<p id="out">The modules did not run.</p>
<script type="module" src="main.js"></script>
EOF

cat > main.js <<'EOF'
import { greet } from './lib/greet.js';
document.getElementById('out').textContent = greet('sumi');
EOF

cat > lib/greet.js <<'EOF'
import { hello } from './words.js';
export const greet = (name) => `${hello}, ${name}: three modules ran.`;
EOF

echo "export const hello = 'Hello';" > lib/words.js
```

## 2. Open the workbench

```sh
sumi .
```

```text
sumi v1.0.0: .
preview: http://127.0.0.1:41841/
http://127.0.0.1:38381/?t=PNEZLVOQPSFFMD2ZJLTPCN3K3K
```

sumi picks two free ports on 127.0.0.1 and opens your browser at the last line: a one-time URL. Its token becomes a session cookie and leaves the address bar. The `preview:` line is the second, read-only origin that serves your pages. On a machine where sumi can't launch a browser, or with `sumi -no-open .`, copy the URL into one yourself.

## 3. Edit Markdown and watch it render

Click `README.md` in the tree. It opens in the editor, and the preview pane renders it. Change `- [ ] your page here` to `- [x] your page here` and press **Ctrl-S** (**Cmd-S** on a Mac). The preview updates as soon as the save lands.

![README.md open in the editor, rendered beside it](../assets/img/workbench-markdown.png)

## 4. Run a page

Click `index.html`. The preview loads it from the preview origin, runs `main.js`, which imports `lib/greet.js`, which imports `lib/words.js`, and the paragraph changes to *Hello, sumi: three modules ran.*

Now open `lib/words.js`, change `'Hello'` to `'Good evening'`, and save. The page reloads by itself: sumi records every file a page loads and reloads it when any of them changes, not only the HTML file.

![index.html running its modules in the preview](../assets/img/workbench-modules.png)

## 5. Drive it from a shell

The tag line above the editor takes Acme-style commands, and `sumi ctl` sends the same commands from any shell inside the tree. Open a second terminal:

```sh
cd ~/sumi-demo
sumi ctl Get README.md         # open a file in the editor
sumi ctl Preview index.html    # show a page in the preview
sumi ctl Look words            # paths whose name contains "words"
sumi ctl Mem                   # what sumi is using right now
```

```text
open README.md
http://127.0.0.1:41841/index.html
lib/words.js
heap 521 KiB · private 1564 KiB · peak 8208 KiB · goroutines 10 · GOMAXPROCS 2
```

`sumi ctl help` lists every command. When you're done, press **Ctrl-C** in the first terminal, or run `sumi ctl Exit`.

## 6. The same tree in a terminal

```sh
sumi tui ~/sumi-demo
```

Use the arrows and **Enter** to open `README.md`. In a terminal 100 columns wide or more, a text preview opens beside the editor. **Ctrl-S** saves, **Ctrl-Z** undoes, **Ctrl-Q** quits. This works over ssh too: `ssh -t host sumi tui ~/notes`. More in [Terminal](terminal.md).

## 7. A first network estimate

How long would eight people on a 4 Mbit/s link, 80 ms away, take to download 2 MiB each?

```sh
sumi sim -mbit 4 -latency 80ms -clients 8 -mib 2
```

```text
link      4 Mbit/s · 80ms one-way · window 256 KiB · 8 client(s) × 2 MiB
estimate  33.717s until the last client finished
clients   first 33.487s · median 33.618s · last 33.717s
moved     16.0 MiB
cost      real 9ms · cpu 10ms · alloc 1.1 MiB · peak RSS 12.5 MiB
```

That is 34 seconds of transfer, computed in 9 milliseconds. The real `net/http` server and client ran over a simulated link on a fake clock, so the answer is the same on every machine, every time. In the workbench, the **Network** pane at the bottom does the same with a chart, and can estimate how long the previewed page takes to load over LAN, Wi-Fi, 4G and 3G. See [Network simulator](network.md).

## 8. Serve it

```sh
sumi serve ~/sumi-demo
```

```text
sumi serve: /home/me/sumi-demo read-only at http://127.0.0.1:8080/
```

A read-only static server with fixed timeouts, for GET and HEAD only. Add `-spa` for a single-page app, which gets `index.html` for any unknown path. To let other machines in, give an address explicitly, such as `-addr 0.0.0.0:8080`; sumi then warns that anyone who can reach the machine can read the tree.

## Where next

- [Concepts](concepts.md): what the tree, the two origins and the fake clock are.
- [Workbench](workbench.md), [Terminal](terminal.md), [Glass](glass.md): each face in depth.
- [Cheat sheet](cheatsheet.md): every key and command on one page.
