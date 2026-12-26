# Release key

`sumi.pub` here is the public half of the key that signs each release's
`SHA256SUMS` (T6.2, `docs/RELEASING.md`). It doesn't exist yet: making it is
the human's step, once, on a machine they trust:

    go run ./tools/sign -G -p keys/sumi.pub -s sumi.sec -c "sumi release key"

Commit `keys/sumi.pub`. Put the whole of `sumi.sec` (both lines) in the
repository secret `SUMI_SIGNING_KEY`, keep an offline copy, and delete the
file. The key has no passphrase, as `signify -n` makes: the secret store
protects it instead.

`release.sh` checks every signature against this file, so a release signed
with any other key fails before it is published.
