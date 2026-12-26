#!/usr/bin/env bash
# record-budget.sh sizes.csv — append this commit's sizes and RSS to the
# budget-data branch, and redraw the dashboard there (T6.3): history.csv
# and index.html, which opens from disk or any static host. The push uses
# GITHUB_TOKEN, so it starts no new workflow run.
set -euo pipefail
csv=$1 sha=$(git rev-parse HEAD) when=$(date -u +%FT%TZ)
git config user.name sumi-ci; git config user.email sumi-ci@users.noreply.github.com
git fetch origin budget-data || true
git worktree add -B budget-data /tmp/bd origin/budget-data 2>/dev/null || git worktree add --orphan -b budget-data /tmp/bd
sed "s|^|$when,$sha,|" "$csv" >> /tmp/bd/history.csv
# A dashboard that fails to draw must not cost the history its row.
if go run ./tools/dashboard -o /tmp/bd/index.html /tmp/bd/history.csv; then git -C /tmp/bd add index.html
else echo "record-budget: dashboard failed; history.csv recorded anyway" >&2; fi
git -C /tmp/bd add history.csv && git -C /tmp/bd commit -qm "budget $sha" && git -C /tmp/bd push -q origin budget-data
