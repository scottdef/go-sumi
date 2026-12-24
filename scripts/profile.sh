#!/usr/bin/env bash
# profile.sh — heap and CPU profiles for CI's profile=true re-run (budget-alert.yml).
set -euo pipefail
export GOTOOLCHAIN=local
mkdir -p prof
for pkg in $(go list ./internal/...); do
  n=$(basename "$pkg")
  GOEXPERIMENT=synctest go test -count=1 -run . -bench . -benchmem \
    -memprofile "prof/$n.mem" -cpuprofile "prof/$n.cpu" -o "prof/$n.test" "$pkg" >/dev/null || true
  [[ -s prof/$n.mem ]] && { echo "== $n: top allocations"; go tool pprof -top -sample_index=alloc_space "prof/$n.mem" 2>/dev/null | sed -n '1,12p'; }
done
