# Release key

`sumi.pub` here is the public half of the key that signs each release's
`SHA256SUMS` (T6.2, `docs/RELEASING.md`). The maintainer made it on 27 Dec
2026, once, on a machine they trust, with:

    go run ./tools/sign -G -p keys/sumi.pub -s sumi.sec -c "sumi release key"

Its key line is
`RWRQ4BcdQy9zc32drGNLVeUyhbHK1tegNtBfAOGsLiZM7lx9VhYT1UXI`.

`keys/sumi.pub` is committed. Put the whole of `sumi.sec` (both lines) in the
repository secret `SUMI_SIGNING_KEY`, keep an offline copy, and delete the
file. The key has no passphrase, as `signify -n` makes: the secret store
protects it instead.

`release.sh` checks every signature against this file, so a release signed
with any other key fails before it is published.
