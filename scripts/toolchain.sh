#!/usr/bin/env bash
# toolchain.sh [DIR] — build go1.24.13 from the GitHub source release, for
# machines where proxy.golang.org is unreachable. Any Go >= 1.22.6 on PATH
# bootstraps it (tested with go1.27.5; about 2 minutes on 2 cores).
set -euo pipefail
v=go1.24.13 dir=${1:-$HOME/sdk}
boot=$(dirname "$(dirname "$(command -v go)")")
mkdir -p "$dir" && cd "$dir"
[[ -x $dir/go-$v/bin/go ]] || {
  curl -fsSL "https://github.com/golang/go/archive/refs/tags/$v.tar.gz" | tar -xz
  (cd "go-$v/src" && GOROOT_BOOTSTRAP=$boot GOTOOLCHAIN=local ./make.bash)
}
"$dir/go-$v/bin/go" version
echo "export PATH=$dir/go-$v/bin:\$PATH"
