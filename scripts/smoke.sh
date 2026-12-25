#!/usr/bin/env bash
# smoke.sh — start sumi on a temp dir and check the workbench comes up:
#   always:   handshake, page and ls over curl
#   always:   the preview origin serves testdata/site and renders its README
#   always:   the chart page names no script but the embedded /echarts.min.js, under a hashed CSP
#   always:   the Network pane's estimate matches `sumi sim` with the same flags (T3.5)
#   always:   a noisy, chained `sumi sim -seed 7` gives the same estimate twice (T4.4)
#   chromium or google-chrome on PATH: --headless --dump-dom shows the rendered tree,
#             the ES-module demo page running in the preview, and the chart page
#             drawn with nothing fetched from outside 127.0.0.1 (else SKIP)
#   firefox and SMOKE_SHOT=file.png:   a headless screenshot, for a human to look at
#   node on PATH: the unit checks of sumi.js's pure helpers
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
tmp=$(mktemp -d)
pid=
trap '[[ -n $pid ]] && kill $pid 2>/dev/null; rm -rf "$tmp"' EXIT
GOEXPERIMENT=${GOEXPERIMENT-synctest} go build -o "$tmp/sumi" ./cmd/sumi # as release builds: the chart runs sim
mkdir -p "$tmp/tree/docs"
printf '# smoke\n' > "$tmp/tree/smoke-readme.md"
printf 'package main\n' > "$tmp/tree/docs/main.go"
cp -R testdata/site "$tmp/tree/site"
"$tmp/sumi" -no-open "$tmp/tree" > "$tmp/out" 2>&1 &
pid=$!
url=
for _ in $(seq 100); do
  url=$(grep -o 'http://127\.0\.0\.1:[0-9]*/?t=[A-Z2-7]*' "$tmp/out" || true)
  [[ -n $url ]] && break
  sleep 0.05
done
[[ -n $url ]] || { cat "$tmp/out"; echo "smoke: sumi printed no URL" >&2; exit 1; }
base=${url%%/\?t=*}

code=$(curl -sS -c "$tmp/jar" -o /dev/null -w '%{http_code}' "$url")
[[ $code == 303 ]] || { echo "smoke: handshake gave $code" >&2; exit 1; }
curl -fsS -b "$tmp/jar" "$base/" | grep -q 'id="tree"'
curl -fsS -b "$tmp/jar" "$base/api/ls?p=." | grep -q 'smoke-readme.md'
echo "ok   handshake, page and ls over curl"
preview=$(curl -fsS -b "$tmp/jar" "$base/api/info" | sed -n 's/^preview //p')
curl -fsS "$preview/site/lib/greet.js" | grep -q 'export const greet'
curl -fsS "$preview/site/README.md?render" | grep -q '<input checked="" disabled="" type="checkbox"> modules'
echo "ok   preview origin serves the demo and renders Markdown ($preview)"
chart="$base/chart/sim?mbit=1.6&latency=150ms&mib=2"
curl -fsS -b "$tmp/jar" -D "$tmp/chart.h" -o "$tmp/chart.html" "$chart"
refs=$(grep -oE '(src|href)="[^"]*"' "$tmp/chart.html" | sort -u | tr '\n' ' ')
[[ $refs == 'src="/echarts.min.js" ' ]] || { echo "smoke: the chart page references $refs" >&2; exit 1; }
grep -qi "^content-security-policy: default-src 'none'; script-src 'self' 'sha256-" "$tmp/chart.h" ||
  { echo "smoke: the chart page lacks its hashed CSP" >&2; exit 1; }
js=$(curl -fsS -b "$tmp/jar" "$base/echarts.min.js" | wc -c)
(( js > 1000000 )) || { echo "smoke: /echarts.min.js is $js bytes" >&2; exit 1; }
echo "ok   chart page uses only the embedded echarts.min.js ($js bytes) under a hashed CSP"
flags=(-mbit 20 -latency 40ms -window 256 -clients 4 -mib 5)
"$tmp/sumi" sim "${flags[@]}" | grep -v '^cost' > "$tmp/sim.cli"
curl -fsS -b "$tmp/jar" "$base/net?run=1&mbit=20&latency=40ms&window=256&clients=4&mib=5" |
  sed -n '/<pre id="report">/,/<\/pre>/p' | sed 's/^ *<pre id="report">//; s/<\/pre>.*//' | grep -v '^cost' | grep . > "$tmp/sim.pane"
diff "$tmp/sim.cli" "$tmp/sim.pane" >&2 || { echo "smoke: the Network pane's estimate differs from sumi sim" >&2; exit 1; }
echo "ok   Network pane estimate matches sumi sim ($(sed -n 's/^estimate  //p' "$tmp/sim.cli"))"
noisy=(-mbit 50 -latency 3ms -jitter 4ms -loss 2 -hop mbit=20,latency=30ms,window=512,jitter=10ms,loss=1 -clients 8 -mib 1)
"$tmp/sumi" sim "${noisy[@]}" -seed 7 | grep -v '^cost' > "$tmp/seed7.a"
"$tmp/sumi" sim "${noisy[@]}" -seed 7 | grep -v '^cost' > "$tmp/seed7.b"
diff "$tmp/seed7.a" "$tmp/seed7.b" >&2 || { echo "smoke: sumi sim -seed 7 gave two different estimates" >&2; exit 1; }
grep -q '^via ' "$tmp/seed7.a" && grep -q '^seed      7 ' "$tmp/seed7.a" || { echo "smoke: the seeded estimate lacks its via and seed lines" >&2; exit 1; }
echo "ok   sumi sim -seed 7 is byte-identical twice, through a noisy hop ($(sed -n 's/^estimate  //p' "$tmp/seed7.a"))"

browser=$(command -v chromium || command -v chromium-browser || command -v google-chrome || command -v google-chrome-stable || true)
if [[ -n $browser ]]; then
  # shellcheck disable=SC2086 # SMOKE_CHROME_FLAGS is a flag list (CI as root needs --no-sandbox)
  dom=$(timeout 60 "$browser" --headless --disable-gpu ${SMOKE_CHROME_FLAGS:-} --user-data-dir="$tmp/chrome" \
    --virtual-time-budget=5000 --dump-dom "$url" 2>/dev/null)
  grep -q 'id="tree"' <<<"$dom" || { echo "smoke: no tree root in the DOM" >&2; exit 1; }
  grep -q 'smoke-readme.md' <<<"$dom" || { echo "smoke: the tree did not render its entries" >&2; exit 1; }
  echo "ok   headless DOM shows the tree ($(basename "$browser"))"
  dom=$(timeout 60 "$browser" --headless --disable-gpu ${SMOKE_CHROME_FLAGS:-} --user-data-dir="$tmp/chrome" \
    --virtual-time-budget=5000 --dump-dom "$preview/site/index.html" 2>/dev/null)
  grep -q 'data-modules="ok"' <<<"$dom" && grep -q 'three modules ran' <<<"$dom" ||
    { echo "smoke: the ES-module demo did not run in the preview" >&2; exit 1; }
  echo "ok   ES-module demo runs in the preview ($(basename "$browser"))"
  # The chart page is guarded: hand chromium the session cookie on the command line's URL via the handshake.
  dom=$(timeout 60 "$browser" --headless --disable-gpu ${SMOKE_CHROME_FLAGS:-} --user-data-dir="$tmp/chrome" \
    --virtual-time-budget=5000 --dump-dom "$url" 2>/dev/null >/dev/null; timeout 60 "$browser" --headless --disable-gpu \
    ${SMOKE_CHROME_FLAGS:-} --user-data-dir="$tmp/chrome" --virtual-time-budget=5000 --dump-dom "$chart" 2>/dev/null)
  grep -q '<svg' <<<"$dom" || { echo "smoke: the chart did not draw" >&2; exit 1; }
  grep -oE '(src|href)="https?://[^"]*"' <<<"$dom" | grep -v '//127\.0\.0\.1:' &&
    { echo "smoke: the chart DOM points outside 127.0.0.1" >&2; exit 1; }
  echo "ok   chart draws, nothing outside 127.0.0.1 ($(basename "$browser"))"
else
  echo "SKIP headless DOM (no chromium or google-chrome on PATH)"
fi

if [[ -n ${SMOKE_SHOT:-} ]] && command -v firefox >/dev/null; then
  timeout 60 firefox --headless --no-remote --profile "$(mkdir -p "$tmp/ff" && echo "$tmp/ff")" \
    --window-size=1280,800 --screenshot "$SMOKE_SHOT" "$url" >/dev/null 2>&1 || true
  [[ -s $SMOKE_SHOT ]] && echo "ok   screenshot in $SMOKE_SHOT (firefox)" || echo "SKIP screenshot (firefox failed)"
fi

if command -v node >/dev/null; then node internal/ui/testdata/check.js; node internal/netpane/testdata/check.js
else echo "SKIP sumi.js checks (no node on PATH)"; fi
