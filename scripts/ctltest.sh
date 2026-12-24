#!/usr/bin/env bash
# ctltest.sh — drive a real sumi with `sumi ctl` from the shell: open, look,
# mem, -json, a stdin batch, a failure's exit status, the discovery file's
# mode, and Exit stopping sumi and removing that file.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
tmp=$(mktemp -d)
pid=
trap '[[ -n $pid ]] && kill $pid 2>/dev/null; rm -rf "$tmp"' EXIT
go build -o "$tmp/sumi" ./cmd/sumi
export XDG_RUNTIME_DIR=$tmp/run
mkdir -p "$tmp/tree/docs" "$XDG_RUNTIME_DIR"
printf '# hi\n' > "$tmp/tree/docs/README.md"
"$tmp/sumi" -no-open "$tmp/tree" > "$tmp/out" 2>&1 &
pid=$!
disc=$XDG_RUNTIME_DIR/sumi/$pid
for _ in $(seq 100); do [[ -s $disc ]] && break; sleep 0.05; done
[[ -s $disc ]] || { cat "$tmp/out"; echo "ctltest: no discovery file" >&2; exit 1; }
fail() { echo "ctltest: $*" >&2; exit 1; }
ctl() { (cd "$tmp/tree/docs" && "$tmp/sumi" ctl "$@"); }

mode=$(stat -c %a "$disc" 2>/dev/null || stat -f %Lp "$disc")
[[ $mode == 600 ]] || fail "discovery file mode $mode, want 600"
[[ $(ctl open docs/README.md) == "open docs/README.md" ]] || fail "open"
[[ $(ctl look readme) == "docs/README.md" ]] || fail "look"
ctl mem | grep -q '^heap .* GOMAXPROCS 2$' || fail "mem: $(ctl mem)"
ctl -json look readme | grep -q '"ok":true' || fail "-json"
[[ $(printf 'New a.txt\nRename a.txt b.txt\nLook b.txt\n' | ctl -) == $'created a.txt\na.txt → b.txt\nb.txt' ]] || fail "stdin batch"
if ctl get nope.md > "$tmp/err"; then fail "a failing command exited 0"; fi
grep -q '^?get: ' "$tmp/err" || fail "failure message: $(cat "$tmp/err")"
[[ $(ctl -list | wc -l) -ge 1 ]] || fail "-list"
echo "ok   sumi ctl: open, look, mem, -json, stdin batch, failure status, discovery file 0600"

[[ $(ctl exit) == exiting ]] || fail "exit"
for _ in $(seq 60); do kill -0 $pid 2>/dev/null || break; sleep 0.05; done
if kill -0 $pid 2>/dev/null; then fail "sumi still running after Exit"; fi
wait $pid || fail "sumi exited $? after Exit"
pid=
[[ ! -e $disc ]] || fail "discovery file left behind"
echo "ok   sumi ctl exit: sumi stopped cleanly and removed its discovery file"
