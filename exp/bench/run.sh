#!/usr/bin/env bash
# run.sh — reproduce docs/PLAN.md §1 with the go on PATH: stripped size, private and total RSS (linux).
set -euo pipefail
cd "$(dirname "$0")"
b=$(mktemp -d)
rss() { awk '/^VmRSS|^RssAnon/{printf "%s %s KiB  ", $1, $2}' /proc/$1/status; }
for d in hello_raw hello_fmt rawnet httpmin httptpl httpfull full core; do
  CGO_ENABLED=0 go build -trimpath -ldflags='-s -w -buildid=' -o "$b/$d" ./$d
  printf '%-10s %9d B  ' $d "$(stat -c%s "$b/$d")"
  case $d in
    hello_*) "$b/$d" sleep >/dev/null & ;;
    core) echo; continue ;;
    *) GOMAXPROCS=2 "$b/$d" & ;;
  esac
  p=$!; sleep 0.5
  for port in 18081 18082 18084 18085 18090; do for i in $(seq 20); do curl -s -o /dev/null "http://127.0.0.1:$port/x" || true; done; done 2>/dev/null
  rss $p; echo; kill $p; wait $p 2>/dev/null || true
done
