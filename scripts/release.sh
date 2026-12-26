#!/usr/bin/env bash
# release.sh — what a tag ships, in dist/ (PLAN §8, P6):
#   1. the binaries, from build.sh (NOBUILD=1 keeps the dist/ already there)
#   2. an SPDX SBOM per binary: tools/sbom, from its build info and sbom.txt
#   3. SHA256SUMS over all of them
#   4. SHA256SUMS.sig (T6.2), when a secret key is given: the key itself in
#      SUMI_SIGNING_KEY (release.yml, from a secret) or a file in
#      SIGN_KEY_FILE. The signature is checked against SIGN_PUB (default
#      keys/sumi.pub), so a key that isn't the published one fails here.
#      REQUIRE_SIGNATURE=1 (release.yml) fails a release without one.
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
go build -trimpath -o "$tmp/sign" ./tools/sign
rm -f dist/*.spdx.json dist/SHA256SUMS dist/SHA256SUMS.sig
for b in dist/sumi-*; do
  "$tmp/sbom" -version "$ver" -extra sbom.txt "$b" > "$b.spdx.json"
done
(cd dist && sha256sum sumi-* > SHA256SUMS)
pub=${SIGN_PUB:-keys/sumi.pub}
if [[ -n ${SUMI_SIGNING_KEY:-} ]]; then
  printf '%s\n' "$SUMI_SIGNING_KEY" | "$tmp/sign" -S -s - -m dist/SHA256SUMS
elif [[ -n ${SIGN_KEY_FILE:-} ]]; then
  "$tmp/sign" -S -s "$SIGN_KEY_FILE" -m dist/SHA256SUMS
elif [[ ${REQUIRE_SIGNATURE:-0} == 1 ]]; then
  echo "release.sh: REQUIRE_SIGNATURE=1 but no key (SUMI_SIGNING_KEY or SIGN_KEY_FILE)" >&2; exit 1
fi
if [[ -f dist/SHA256SUMS.sig ]]; then
  [[ -f $pub ]] || { echo "release.sh: no public key at $pub to check the signature against" >&2; exit 1; }
  "$tmp/sign" -C -p "$pub" -x dist/SHA256SUMS.sig > /dev/null
  echo "release.sh: SHA256SUMS signed; checked against $pub"
fi
echo "release.sh: $(ls dist | wc -l) files in dist/ for $ver"
