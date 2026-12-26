#!/usr/bin/env bash
# rssgate.sh — memory and idle-CPU gates for the workbench (Linux; PLAN §1, §9).
#   1. start sumi on a temp tree holding a 100 MiB sparse file
#   2. VmRSS after 1 s idle                                   ≤ IDLE_KIB (12 MiB)
#   3. 200 mixed requests (ls, GET, PUT, ETag conflicts), then 8 parallel GETs of the 100 MiB file,
#      then a search across 100 MiB of text (T3.2), then a charted sim estimate (T3.4)
#   4. VmHWM                                                  ≤ PEAK_KIB (24 MiB)
#   5. CPU over 10 s idle                                     ≤ 1 tick
#   6. sumi tui in a pty (T4.3): idle VmRSS, then a 4 MiB file opened, paged, edited and
#      saved through its mapping, then VmHWM and idle CPU, the same gates
#   7. sumi-glass headless on PLAN.md at 1920×1080 (T5.8): idle VmRSS ≤ 18 MiB,
#      paged through, VmHWM ≤ 24 MiB, idle CPU
# RSS_CSV=file also appends each gate as a CSV row (ci.yml: to sizes.csv).
# Builds its own binary with the release flags, so a stale dist/ is never gated.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
[[ $(uname) == Linux ]] || { echo "rssgate: SKIP (Linux only)"; exit 0; }
IDLE_KIB=$((12 << 10)) PEAK_KIB=$((24 << 10)) IDLE_SECS=${IDLE_SECS:-10}

tmp=$(mktemp -d)
pid= spid=
trap '[[ -n $pid ]] && kill $pid 2>/dev/null; [[ -n $spid ]] && kill $spid 2>/dev/null; rm -rf "$tmp"' EXIT
bin=$tmp/sumi
CGO_ENABLED=0 GOEXPERIMENT=synctest go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$bin" ./cmd/sumi
mkdir -p "$tmp/tree/docs"
truncate -s 100M "$tmp/tree/big.bin"
printf '# notes\n' > "$tmp/tree/docs/notes.md"
for i in $(seq 20); do printf 'file %d\n' "$i" > "$tmp/tree/docs/f$i.txt"; done
mkdir -p "$tmp/tree/text"
for i in $(seq 25); do # 25 × 4 MiB of text, one needle in each (yes | head ends in SIGPIPE: hence || true)
  { yes 'the quick brown fox jumps over the lazy dog, again and again 0123456789' | head -c 2M || true
    printf 'needle %d is here\n' "$i"
    yes 'pack my box with five dozen liquor jugs, and then some more of them 9876543210' | head -c 2M || true; } > "$tmp/tree/text/t$i.txt"
done

"$bin" -no-open "$tmp/tree" > "$tmp/out" 2>&1 &
pid=$!
url=
for _ in $(seq 100); do
  url=$(grep -o 'http://127\.0\.0\.1:[0-9]*/?t=[A-Z2-7]*' "$tmp/out" || true)
  [[ -n $url ]] && break
  sleep 0.05
done
[[ -n $url ]] || { cat "$tmp/out"; echo "rssgate: no URL" >&2; exit 1; }
base=${url%%/\?t=*}
kib() { awk -v k="$1:" '$1 == k { print $2 }' "/proc/$pid/status"; }
ticks() { awk '{ print $14 + $15 }' "/proc/$pid/stat"; } # utime + stime
fails=0
gate() { # name value limit unit
  local verdict=ok
  if (( $2 <= $3 )); then printf 'ok   %-28s %6s %s (gate %s)\n' "$1" "$2" "$4" "$3"
  else printf 'FAIL %-28s %6s %s (gate %s)\n' "$1" "$2" "$4" "$3"; fails=1; verdict=OVER; fi
  # RSS_CSV=file appends sizegate-style rows for the budget history (T6.3):
  # rss/<name>,bytes,limit bytes,verdict; cpu/<name>,ticks,limit,verdict.
  if [[ -n ${RSS_CSV:-} ]]; then
    local id=${1// /-} k=1 kind=cpu
    [[ $4 == KiB ]] && k=1024 kind=rss
    printf '%s/%s,%s,%s,%s\n' "$kind" "$id" $(( $2 * k )) $(( $3 * k )) "$verdict" >> "$RSS_CSV"
  fi
}

curl -sS -c "$tmp/jar" -o /dev/null "$url"
sleep 1
gate "idle VmRSS" "$(kib VmRSS)" $IDLE_KIB KiB

# 200 mixed requests: 50 rounds of ls, GET, PUT with the right ETag, PUT with a stale one
c() { curl -sS -b "$tmp/jar" "$@"; }
codes=$tmp/codes
for i in $(seq 50); do
  c -o /dev/null -w '%{http_code}\n' "$base/api/ls?p=docs" >> "$codes"
  c -o /dev/null -D "$tmp/hdr" -w '%{http_code}\n' "$base/f/docs/notes.md" >> "$codes"
  etag=$(awk 'tolower($1) == "etag:" { sub(/\r$/, "", $2); print $2 }' "$tmp/hdr")
  c -o /dev/null -w '%{http_code}\n' -X PUT -H 'X-Sumi: 1' -H "If-Match: $etag" \
    --data-binary "# notes, round $i" "$base/f/docs/notes.md" >> "$codes"
  c -o /dev/null -w '%{http_code}\n' -X PUT -H 'X-Sumi: 1' -H "If-Match: $etag" \
    --data-binary "stale" "$base/f/docs/notes.md" >> "$codes"
done
want=$(printf '200\n200\n204\n412\n%.0s' $(seq 50))
[[ $(cat "$codes") == "$want" ]] || { echo "rssgate: unexpected status codes:"; sort "$codes" | uniq -c; exit 1; }
echo "ok   200 mixed requests          (ls · GET · PUT 204 · PUT 412, ×50)"

for _ in $(seq 8); do c -o /dev/null "$base/f/big.bin" & done
wait $(jobs -p | grep -v "^$pid$") 2>/dev/null || true
echo "ok   8 parallel GETs of 100 MiB"
t0=$(date +%s%N)
found=$(c "$base/api/search?q=needle%20%5B0-9%5D%2B" | tee "$tmp/search" | grep -c 'needle [0-9]* is here' || true)
ms=$(( ($(date +%s%N) - t0) / 1000000 ))
[[ $found == 25 ]] || { echo "rssgate: search found $found of 25 needles:"; tail -3 "$tmp/search"; exit 1; }
echo "ok   search of 100 MiB of text    25/25 needles in ${ms} ms ($(tail -1 "$tmp/search"))"
code=$(c -o /dev/null -w '%{http_code}' "$base/chart/sim?mbit=20&latency=40ms&window=256&clients=16&mib=20")
[[ $code == 200 ]] || { echo "rssgate: chart page gave $code"; exit 1; }
echo "ok   chart of a sim estimate     (16 clients × 20 MiB over 4G, in the server)"
gate "peak VmHWM" "$(kib VmHWM)" $PEAK_KIB KiB
gate "VmRSS after load" "$(kib VmRSS)" $PEAK_KIB KiB

sleep 1 # let the last connections close
t0=$(ticks)
sleep "$IDLE_SECS"
gate "idle CPU over ${IDLE_SECS}s" $(( $(ticks) - t0 )) 1 ticks

# The terminal face, in a pty from script(1), with keys through a fifo.
kill $pid; wait $pid 2>/dev/null || true; pid=
if ! command -v script >/dev/null; then echo "SKIP tui gates (no script(1))"; exit $fails; fi
mkfifo "$tmp/keys"
script -qfc "$bin tui $tmp/tree" /dev/null < "$tmp/keys" > "$tmp/tui.out" 2>&1 &
spid=$!
exec 3> "$tmp/keys"
for _ in $(seq 100); do
  pid=$(pgrep -n -f "^$bin tui" || true)
  [[ -n $pid ]] && break
  sleep 0.05
done
[[ -n $pid ]] || { echo "rssgate: sumi tui didn't start"; exit 1; }
sleep 1
gate "tui idle VmRSS" "$(kib VmRSS)" $IDLE_KIB KiB
key() { printf "$1" >&3; sleep 0.2; }
size0=$(stat -c %s "$tmp/tree/text/t1.txt")
key '\e[B'; key '\r'; key '\r'          # text/, then text/t1.txt (4 MiB)
for _ in $(seq 50); do printf '\e[6~' >&3; done; sleep 0.5
key 'x'; key '\x13'; sleep 0.5             # type, then ^S: a streamed save of 4 MiB
(( $(stat -c %s "$tmp/tree/text/t1.txt") == size0 + 1 )) || { echo "rssgate: tui didn't save the edit"; exit 1; }
echo "ok   tui: opened, paged ×50, edited and saved a 4 MiB file"
gate "tui peak VmHWM" "$(kib VmHWM)" $PEAK_KIB KiB
t0=$(ticks)
sleep 5
gate "tui idle CPU over 5s" $(( $(ticks) - t0 )) 1 ticks
key '\x11'
wait $spid || { echo "rssgate: sumi tui exited badly"; exit 1; }
spid= pid=

# sumi glass (T5.8): PLAN.md at 1920×1080 on the headless screen, which
# paints every frame and drops it, with keys on stdin. Its idle gate is
# 18 MiB (decided by the human, 25 Dec 2026): about 9 MiB of it is the
# binary's own resident pages. Peak keeps the 24 MiB gate.
GLASS_IDLE_KIB=$((18 << 10))
gbin=$tmp/sumi-glass
CGO_ENABLED=0 GOEXPERIMENT=synctest go build -trimpath -buildvcs=false -tags glass -ldflags='-s -w -buildid=' -o "$gbin" ./cmd/sumi
mkdir -p "$tmp/docs"
cp docs/PLAN.md docs/TASKS.md "$tmp/docs/"
mkfifo "$tmp/gkeys"
"$gbin" glass -backend headless -size 1920x1080 "$tmp/docs/PLAN.md" < "$tmp/gkeys" > "$tmp/glass.out" 2>&1 &
pid=$!
exec 5> "$tmp/gkeys"
sleep 1.5
gate "glass idle VmRSS" "$(kib VmRSS)" $GLASS_IDLE_KIB KiB
t0=$(ticks)
for _ in $(seq 100); do printf '\e[6~' >&5; done          # PgDn ×100: the whole page
for _ in $(seq 60); do printf 'k' >&5; done               # and back up a little
sleep 1.5
(( $(ticks) - t0 > 0 )) || { echo "rssgate: glass drew nothing"; exit 1; }
echo "ok   glass: PLAN.md at 1920×1080, paged ×100 and back"
gate "glass peak VmHWM" "$(kib VmHWM)" $PEAK_KIB KiB
gate "glass VmRSS after paging" "$(kib VmRSS)" $GLASS_IDLE_KIB KiB
t0=$(ticks)
sleep 5
gate "glass idle CPU over 5s" $(( $(ticks) - t0 )) 1 ticks
printf q >&5
wait $pid || { echo "rssgate: sumi glass exited badly:"; cat "$tmp/glass.out"; exit 1; }
pid=
exit $fails
