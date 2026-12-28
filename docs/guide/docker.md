# Docker

sumi is one static binary, so its image is the binary and two empty folders on `scratch`: about 11 MiB, with no shell, no libc and no package manager. Every example on this page was run against the Dockerfiles in [`docs/examples/`](https://github.com/scottdef/go-sumi/tree/main/docs/examples).

| Face | Works in a container? | How |
|---|---|---|
| `sim` | ✓ | `docker run --rm sumi sim …` |
| `serve` | ✓ | publish a port; serve listens on `0.0.0.0` inside |
| `tunnel` | ✓ | listen on `0.0.0.0` inside; best in Compose |
| `tui` | ✓ | `-it` for a terminal, `--user` for file ownership |
| workbench | ✓ on Linux, with `--network host` | the browser runs on the host |
| `glass` | ✓ with the X11 socket | sumi-glass image |

## Build the image

### From source

[`docs/examples/Dockerfile`](https://github.com/scottdef/go-sumi/blob/main/docs/examples/Dockerfile) builds with the official `golang:1.24.13` image, with `GOEXPERIMENT=synctest`, and copies the binary into `scratch`. Run it from the repository root:

```sh
docker build -f docs/examples/Dockerfile -t sumi .
docker build -f docs/examples/Dockerfile --build-arg TAGS=glass -t sumi-glass .
docker run --rm sumi version
```

```text
sumi dev synctest=true glass=false
```

Add `--build-arg VERSION=v1.0.0` to stamp a version. The build stage cross-compiles, so other platforms need no emulation:

```sh
docker buildx build --platform linux/amd64,linux/arm64 -f docs/examples/Dockerfile -t you/sumi --push .
```

The build is reproducible: the same source gives the same image digest. A `Dockerfile.dockerignore` beside it keeps `.git`, `infra/` (and its Terraform state) and any `*.sec` key out of the build context.

### From a release

[`docs/examples/Dockerfile.release`](https://github.com/scottdef/go-sumi/blob/main/docs/examples/Dockerfile.release) downloads a published binary for the target architecture, checks it against the release's `SHA256SUMS`, and fails the build if the name isn't listed or the sum doesn't match:

```sh
docker build -f docs/examples/Dockerfile.release -t sumi .
docker build -f docs/examples/Dockerfile.release --build-arg BIN=sumi-glass -t sumi-glass .
docker build -f docs/examples/Dockerfile.release --build-arg VERSION=v1.0.0 -t sumi:1.0.0 .
```

This checks the checksum, not the signature. To verify the signature too, check `SHA256SUMS` with the key from the repository first ([Installation](installation.md#check-a-download)) and pin the sum in your own Dockerfile with `ADD --checksum=sha256:…`.

### What's in the image

```dockerfile
FROM scratch
COPY --from=build /out/sumi /sumi
COPY --from=build /out/fs/ /          # /tmp (mode 1777) and /work (owned by nobody)
ENV HOME=/tmp XDG_RUNTIME_DIR=/tmp
USER 65534:65534
WORKDIR /work
EXPOSE 8080
ENTRYPOINT ["/sumi"]
CMD ["serve", "-addr", "0.0.0.0:8080", "/work"]
```

- It runs as `nobody` by default. Pass `--user "$(id -u):$(id -g)"` whenever sumi should write to a folder you mount, so the files stay yours.
- `/tmp` exists, sticky and world-writable, because `sumi ctl` keeps its discovery files in `$XDG_RUNTIME_DIR/sumi/`.
- With no arguments, the container serves `/work` read-only on port 8080.

## Estimate with sim

Nothing to mount, nothing to publish:

```sh
docker run --rm sumi sim -mbit 4 -latency 80ms -clients 8 -mib 2
```

```text
link      4 Mbit/s · 80ms one-way · window 256 KiB · 8 client(s) × 2 MiB
estimate  33.717s until the last client finished
clients   first 33.487s · median 33.618s · last 33.717s
moved     16.0 MiB
cost      real 9ms · cpu 10ms · alloc 1.1 MiB · peak RSS 12.2 MiB
```

The estimate is identical to the one on the host, to the millisecond: the fake clock doesn't care where it runs. sumi stays inside its budget under a hard container limit too:

```sh
docker run --rm --memory 32m --memory-swap 32m --cpus 2 sumi sim -mbit 100 -latency 20ms -clients 64 -mib 4
```

```text
link      100 Mbit/s · 20ms one-way · window 256 KiB · 64 client(s) × 4 MiB
estimate  21.515s until the last client finished
clients   first 21.412s · median 21.475s · last 21.515s
moved     256.0 MiB
cost      real 135ms · cpu 148ms · alloc 9.1 MiB · peak RSS 22.1 MiB
```

## Serve a site

The default command. Mount the site read-only and publish the port, on loopback unless you mean otherwise:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD:/work:ro" sumi
```

```text
sumi serve: /work read-only at http://[::]:8080/
sumi serve: listening beyond loopback ([::]:8080): anyone who can reach this machine can read the tree
```

The warning is about the container's own network; the `-p 127.0.0.1:…` mapping is what decides who can reach it from outside. For a single-page app:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/dist:/work:ro" sumi serve -addr 0.0.0.0:8080 -spa /work
```

## A site behind a simulated 3G link

[`docs/examples/compose.yaml`](https://github.com/scottdef/go-sumi/blob/main/docs/examples/compose.yaml) runs your site twice: as it is on port 8080, and through a `sumi tunnel` shaped like the Network pane's 3G preset (1.6 Mbit/s, 150 ms one-way) on port 9000.

```yaml
services:
  site:
    image: sumi
    command: ["serve", "-addr", "0.0.0.0:8080", "/work"]
    volumes:
      - ${SITE:-.}:/work:ro
    ports:
      - "127.0.0.1:8080:8080"
  slow:
    image: sumi
    command: ["tunnel", "-listen", "0.0.0.0:9000", "-to", "site:8080",
              "-mbit", "1.6", "-latency", "150ms"]
    depends_on: [site]
    ports:
      - "127.0.0.1:9000:9000"
```

```sh
SITE=./my-site docker compose -f docs/examples/compose.yaml up
```

Open `http://127.0.0.1:9000/` in a browser to feel your site on 3G. Here a browser works through the tunnel, because `site` listens beyond loopback, on the private Compose network, so it doesn't pin the `Host` header ([why that matters](network.md#estimate-then-measure)). The tunnel's output shows in the Compose log every 2 s.

Measured against the estimate, for a 256 KiB file:

```sh
curl -s -o /dev/null -w 'direct %{time_total}s\n' http://127.0.0.1:8080/photo.jpg
curl -s -o /dev/null -w '3G     %{time_total}s\n' http://127.0.0.1:9000/photo.jpg
docker run --rm sumi sim -mbit 1.6 -latency 150ms -mib 0.25 | grep estimate
```

```text
direct 0.001010s
3G     1.613858s
estimate  1.612s until the last client finished
```

## Edit in the terminal

Give the container a terminal (`-it`) and your user id:

```sh
docker run --rm -it --user "$(id -u):$(id -g)" -v "$PWD:/work" sumi tui /work
```

The [terminal face](terminal.md) works exactly as on the host, preview included, and saves land in your folder owned by you.

## The workbench

The workbench listens on two random ports on the container's 127.0.0.1, and requires every request to name exactly that address in `Host`. Port publishing (`-p`) can't satisfy either, so share the host's network instead. This works with Docker Engine on Linux, and with Docker Desktop where host networking is enabled:

```sh
docker run --rm --name sumi-wb --network host \
  --user "$(id -u):$(id -g)" -v "$PWD:/work" sumi -no-open /work
```

```text
sumi v1.0.0: /work
preview: http://127.0.0.1:46183/
http://127.0.0.1:45575/?t=GK7KVIWEUGIGYR3RUUYXCTYE4S
```

Open the last URL in your browser on the host. Everything works as with a local binary: editing, the Network pane, and live reload, which follows files you change on the host as well. Keep `-no-open`, since there is no browser inside the container to launch.

`sumi ctl` works from inside the container, with `-w` setting the directory it uses to pick the tree:

```sh
docker exec -w /work sumi-wb /sumi ctl Mem
docker exec -w /work/lib sumi-wb /sumi ctl Look words
docker exec sumi-wb /sumi ctl New scratch.md
```

```text
heap 513 KiB · private 1508 KiB · peak 8216 KiB · goroutines 10 · GOMAXPROCS 2
lib/words.js
created scratch.md
```

## Glass

Build the `sumi-glass` image, then hand the container your X server's socket and a cookie that works under any hostname, since the container has its own:

```sh
touch /tmp/.docker.xauth
xauth nlist "$DISPLAY" | sed -e 's/^..../ffff/' | xauth -f /tmp/.docker.xauth nmerge -

docker run --rm --user "$(id -u):$(id -g)" \
  -e DISPLAY -e XAUTHORITY=/xauth -v /tmp/.docker.xauth:/xauth:ro \
  -v /tmp/.X11-unix:/tmp/.X11-unix -v "$PWD:/work:ro" \
  sumi-glass glass /work
```

`--user` lets glass read the cookie file, which is private to you. Without a cookie, the server refuses: `sumi glass: x11: the server refused the connection: No protocol specified`.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `sumi ctl: ctl: mkdir /tmp/sumi: permission denied` | an image whose `/tmp` isn't writable by the container's user. Use the Dockerfiles here, or set `XDG_RUNTIME_DIR` to a writable folder |
| saved files owned by `nobody`, or `permission denied` on save | add `--user "$(id -u):$(id -g)"` |
| the workbench URL doesn't load with `-p` | the workbench needs `--network host`; see [above](#the-workbench) |
| `403` through a tunnel to a loopback server | the server checks `Host`; serve on `0.0.0.0` inside a private network, as in the Compose example |
| `sumi tui: needs a terminal on stdin and stdout` | add `-it` |
| `sumi sim` says the binary was built without `GOEXPERIMENT=synctest` | rebuild with the Dockerfile here, which sets it |
