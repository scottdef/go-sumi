#!/usr/bin/env bash
# release.sh — what a tag ships, in dist/ (PLAN §8, P6):
#   1. the binaries, from build.sh (NOBUILD=1 keeps the dist/ already there)
#   2. an SPDX SBOM per binary: tools/sbom, from its build info and sbom.txt
#   3. SHA256SUMS over all of them
# Reproducible: SOURCE_DATE_EPOCH is the commit's time, so a second run on
# the same commit gives the same SHA256SUMS (release.yml checks it).
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
ver=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || echo 0)}
export SOURCE_DATE_EPOCH
[[ ${NOBUILD:-0} == 1 ]] || VERSION=$ver scripts/build.sh
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
go build -trimpath -o "$tmp/sbom" ./tools/sbom
rm -f dist/*.spdx.json dist/SHA256SUMS
for b in dist/sumi-*; do
  "$tmp/sbom" -version "$ver" -extra sbom.txt "$b" > "$b.spdx.json"
done
(cd dist && sha256sum sumi-* > SHA256SUMS)
echo "release.sh: $(ls dist | wc -l) files in dist/ for $ver"
