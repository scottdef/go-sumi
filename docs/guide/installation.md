# Installation

sumi is one file. Download the binary for your system, check it, and put it on your PATH. There is nothing else to install: no runtime, no configuration files, no network access.

## Pick a binary

Each release on the [releases page](https://github.com/scottdef/go-sumi/releases) carries one binary per system, named `sumi-<os>-<arch>`, and a `sumi-glass-<os>-<arch>` wherever glass is built.

| System | sumi | sumi-glass |
|---|---|---|
| Linux amd64, arm64, riscv64 | `sumi-linux-amd64` … | `sumi-glass-linux-amd64` … |
| macOS amd64, arm64 | `sumi-darwin-arm64` … | |
| Windows amd64, arm64 | `sumi-windows-amd64.exe` … | `sumi-glass-windows-amd64.exe` (amd64 only) |
| FreeBSD, OpenBSD amd64 | `sumi-freebsd-amd64`, `sumi-openbsd-amd64` | `sumi-glass-freebsd-amd64`, `sumi-glass-openbsd-amd64` |
| Plan 9 amd64 | `sumi-plan9-amd64` | `sumi-glass-plan9-amd64` |

**sumi or sumi-glass?** sumi-glass is sumi plus [glass](glass.md), its own HTML and CSS renderer, so it can show documents on machines without a browser. It costs about 2 MiB more on disk (13.1 MiB against 10.9 MiB) and 4 to 6 MiB more memory while idle. Take plain sumi unless you need glass.

## Linux, macOS and the BSDs

```sh
VERSION=v1.0.0
BIN=sumi-linux-amd64          # or sumi-darwin-arm64, sumi-glass-linux-amd64, …
curl -LO https://github.com/scottdef/go-sumi/releases/download/$VERSION/$BIN
curl -LO https://github.com/scottdef/go-sumi/releases/download/$VERSION/SHA256SUMS
curl -LO https://github.com/scottdef/go-sumi/releases/download/$VERSION/SHA256SUMS.sig
```

Check it (next section), then install it as `sumi`:

```sh
chmod +x $BIN
mkdir -p ~/.local/bin && mv $BIN ~/.local/bin/sumi
sumi version
```

```text
sumi v1.0.0 synctest=true glass=false
```

`synctest=true` means the binary was built with the fake clock that runs `sumi sim` and the Network pane. `glass=true` means it is a sumi-glass build.

On macOS, a binary downloaded with a browser is quarantined. Clear the flag after you have checked it: `xattr -d com.apple.quarantine ~/.local/bin/sumi`. Files fetched with `curl` aren't flagged.

## Windows

Download `sumi-windows-amd64.exe` (or `-arm64.exe`), rename it `sumi.exe`, and put it in a folder on your `PATH`. Everything works the same in PowerShell or `cmd`:

```powershell
sumi.exe version
sumi.exe C:\Users\me\notes
```

## Check a download

Each release carries `SHA256SUMS`, signed as `SHA256SUMS.sig`, and an SPDX SBOM per binary (`<binary>.spdx.json`). The public key is [`keys/sumi.pub`](https://github.com/scottdef/go-sumi/blob/main/keys/sumi.pub) in the repository. Take the key from the repository, not from the release page: whoever controls a release controls the files beside it.

With OpenBSD's signify (on Debian and Ubuntu, both the package and the command are called `signify-openbsd`):

```sh
curl -LO https://raw.githubusercontent.com/scottdef/go-sumi/main/keys/sumi.pub
signify -V -p sumi.pub -m SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

Or with only Go, which also works on Windows and Plan 9. From a clone of the repository, it checks the signature, then every file listed that is present beside it:

```sh
go run ./tools/sign -C -p keys/sumi.pub -x path/to/SHA256SUMS.sig
```

[Releasing](../RELEASING.md) explains how releases are built, signed and checked.

## Build from source

sumi needs **Go 1.24.13 exactly**. Release builds use `GOEXPERIMENT=synctest`, which exists only in Go 1.24 and 1.25 and was removed in 1.26. If you don't have Go 1.24.13, `scripts/toolchain.sh` builds it from GitHub's source release using any newer Go, in about two minutes, and prints the `PATH` line to use.

```sh
git clone https://github.com/scottdef/go-sumi && cd go-sumi
go version                        # must say go1.24.13; if not:
scripts/toolchain.sh              #   builds it, then prints a PATH line to run
export GOTOOLCHAIN=local

scripts/verify.sh                 # every gate: gofmt, vet, tests ×2, fuzz smoke, build, sizes, deps
scripts/build.sh                  # every binary into dist/, reproducibly
ls dist/
```

For just one binary, for this machine:

```sh
CGO_ENABLED=0 GOEXPERIMENT=synctest go build -trimpath -o sumi ./cmd/sumi
CGO_ENABLED=0 GOEXPERIMENT=synctest go build -trimpath -tags glass -o sumi-glass ./cmd/sumi
```

`SYNCTEST=0 scripts/build.sh` builds without the experiment. Everything works except `sumi sim` and the Network pane's estimates, which say the binary was built without `GOEXPERIMENT=synctest` and exit 1.

The only third-party module is `github.com/go-echarts/go-echarts/v2`, for the Network pane's charts. `verify.sh` checks that it is the only module linked into the binary.

## Uninstall

Delete the binary. sumi keeps nothing else, apart from one small file per running workbench in `$XDG_RUNTIME_DIR/sumi/` (or your cache folder's `sumi/run/`), which it removes when it exits. Files you trashed stay in each tree's `.sumi-trash/` until you delete them.

## Next

The [quick start](quick-start.md) takes you from here to a live preview and a first network estimate.
