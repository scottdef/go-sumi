#!/usr/bin/env bash
# verify.sh — every gate, in order. Exit 0 means the work is done.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
step() { printf '\n== %s\n' "$*"; }

v=$(go env GOVERSION)
[[ $v == go1.24.13 ]] || { echo "verify: need go1.24.13, have $v — run scripts/toolchain.sh" >&2; exit 1; }

step gofmt
out=$(find . -name '*.go' -not -path './.git/*' -print0 | xargs -0 gofmt -l)
[[ -z $out ]] || { echo "$out"; exit 1; }

step "banned imports"
if grep -rEn --include='*.go' '"(mime|text/template)"' cmd internal tools; then exit 1; fi
# unsafe is allowed like the standard library (D5) except where security is
# the primary concern: the PLAN §6 control packages and untrusted-input parsers.
no_unsafe="cmd tools internal/root internal/guard internal/session internal/server
  internal/static internal/preview internal/api internal/ui internal/workbench
  internal/ctl internal/launch internal/mimetab internal/search
  internal/md internal/hl internal/tui"
for d in internal/glass/html internal/glass/css internal/glass/x11 internal/glass/wayland internal/glass/viewer; do [[ -d $d ]] && no_unsafe+=" $d"; done
# shellcheck disable=SC2086
if grep -rEn --include='*.go' '"unsafe"' $no_unsafe; then echo "unsafe in a security-critical package (CLAUDE.md rule 2)"; exit 1; fi
bad=$(grep -rl --include='*.go' '"testing/synctest"' cmd internal tools | grep -vE '^internal/bubble/|_test\.go$' || true)
[[ -z $bad ]] || { echo "testing/synctest imported outside internal/bubble: $bad"; exit 1; }
echo ok

step "vet (plain)";    go vet ./...
step "vet (synctest)"; GOEXPERIMENT=synctest go vet ./...
step "test (plain)";   go test -count=1 ./...
step "glass build (-tags glass)"
go vet -tags glass ./cmd/sumi && go test -count=1 -tags glass ./cmd/sumi -run Glass
step "test (synctest, race)"
if command -v gcc >/dev/null; then GOEXPERIMENT=synctest go test -count=1 -race ./...
else GOEXPERIMENT=synctest go test -count=1 ./...; echo "(no gcc: -race skipped)"; fi
step "estimate vs. measure, without -race (T3.7's timing gate)"
GOEXPERIMENT=synctest go test -count=1 -run '^TestEstimateVsMeasure$' -v ./internal/netpane | grep -E 'estimate|FAIL|^ok'

step "fuzz (${FUZZTIME:-5s} per target)"; scripts/fuzz.sh "${FUZZTIME:-5s}" | grep -E '^(fuzz|ok|FAIL)'
step build;    scripts/build.sh
step sizegate; go run ./tools/sizegate budget.txt dist/

step "release files (SBOMs, SHA256SUMS, a signature by a throwaway key)"
kd=$(mktemp -d)
go run ./tools/sign -G -p "$kd/verify.pub" -s "$kd/verify.sec" -c "verify.sh throwaway"
NOBUILD=1 SIGN_KEY_FILE="$kd/verify.sec" SIGN_PUB="$kd/verify.pub" scripts/release.sh
(cd dist && sha256sum --quiet -c SHA256SUMS) && echo "SHA256SUMS checks"
go run ./tools/sign -C -p "$kd/verify.pub" -x dist/SHA256SUMS.sig | tail -1
rm -rf "$kd" dist/SHA256SUMS.sig # never leave a throwaway signature beside a build

step "linked dependencies"
deps=$(go version -m dist/sumi-linux-amd64 | awk '$1=="dep"{print $2}')
[[ $deps == github.com/go-echarts/go-echarts/v2 ]] || { echo "want exactly go-echarts (PLAN §8), linked: ${deps:-none}"; exit 1; }
echo "$deps"

step smoke
scripts/smoke.sh

step "ctl from the shell"
if [[ $(uname) != MINGW* ]]; then scripts/ctltest.sh; else echo "SKIP (Unix only)"; fi

step "rss gate"
if [[ -x scripts/rssgate.sh && $(uname) == Linux ]]; then scripts/rssgate.sh
else echo "SKIP (Linux only)"; fi

printf '\nverify: all gates passed\n'
