#!/usr/bin/env bash
# build.sh — every target, static, stripped, reproducible. Output: dist/
# Release builds carry GOEXPERIMENT=synctest (sumi sim); SYNCTEST=0 leaves it out.
set -euo pipefail
ver=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
tags=${TAGS:-}
exp=synctest; [[ ${SYNCTEST:-1} == 0 ]] && exp=
targets=${TARGETS:-"linux/amd64 linux/arm64 linux/riscv64 darwin/amd64 darwin/arm64
  windows/amd64 windows/arm64 freebsd/amd64 openbsd/amd64 plan9/amd64"}
case $(go env GOVERSION) in go1.24.*) ;; *) echo "build.sh: need go1.24.x, have $(go env GOVERSION)" >&2; exit 1;; esac
rm -rf dist && mkdir -p dist
for t in $targets; do
  os=${t%/*} arch=${t#*/} ext=
  [[ $os == windows ]] && ext=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOEXPERIMENT=$exp go build -trimpath -buildvcs=false -tags "$tags" \
    -ldflags "-s -w -buildid= -X main.version=$ver" \
    -o "dist/sumi-$os-$arch$ext" ./cmd/sumi
done
# sumi-glass (PLAN §5.11, T5.8): sumi plus glass, the renderer that needs
# no browser. X11 works on every Unix; the framebuffer only on Linux.
# GLASS=0 skips it.
glass_targets=${GLASS_TARGETS:-"linux/amd64 linux/arm64 linux/riscv64 freebsd/amd64 openbsd/amd64"}
[[ ${GLASS:-1} == 0 ]] && glass_targets=
for t in $glass_targets; do
  os=${t%/*} arch=${t#*/}
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOEXPERIMENT=$exp go build -trimpath -buildvcs=false -tags "glass $tags" \
    -ldflags "-s -w -buildid= -X main.version=$ver" \
    -o "dist/sumi-glass-$os-$arch" ./cmd/sumi
done
(cd dist && sha256sum sumi-* > SHA256SUMS)
