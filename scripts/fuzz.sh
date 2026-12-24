#!/usr/bin/env bash
# fuzz.sh DURATION — run every Fuzz target in the module for DURATION each.
# (go test -fuzz takes exactly one target in one package per invocation.)
set -euo pipefail
t=${1:-30s}
for pkg in $(go list ./...); do
  for fn in $(go test -list '^Fuzz' "$pkg" | grep '^Fuzz' || true); do
    echo "fuzz $pkg $fn"
    go test "$pkg" -run '^$' -fuzz "^$fn\$" -fuzztime "$t"
  done
done
