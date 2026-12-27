# Releasing sumi

A release is a tag `v*` pushed to `main`. `.github/workflows/release.yml`
does the rest. This file covers what it does, the one-time setup it needs,
and how anyone can check its output.

## What a release contains

`scripts/release.sh` puts these in `dist/`:

| File | What it is |
|---|---|
| `sumi-<os>-<arch>[.exe]` | 10 plain binaries |
| `sumi-glass-<os>-<arch>[.exe]` | 7 binaries with glass |
| `<binary>.spdx.json` | an SPDX 2.3 SBOM per binary (`tools/sbom`) |
| `SHA256SUMS` | sha256sum lines for all of the above |
| `SHA256SUMS.sig` | an Ed25519 signature of `SHA256SUMS`, in signify's format (`tools/sign`) |

**Reproducible.** Every binary is built with `-trimpath -buildvcs=false`
and an empty build id. `SOURCE_DATE_EPOCH` is set from the commit's time,
for the SBOMs. Ed25519 signatures are deterministic too, so building one
commit twice gives the same bytes. release.yml builds twice and diffs
`SHA256SUMS`.

**SBOM.** Each one lists:
- sumi, with the binary's SHA-256;
- the Go standard library, as a purl;
- go-echarts, as a purl, with its go.sum hash;
- what sumi embeds as data: `echarts.min.js` 5.4.3 and, in glass builds,
  the Go fonts.

Licenses and the embedded parts come from `sbom.txt`, so update that file
whenever something new is vendored.

## The workflow, step by step

1. Check out the tag; set up Go 1.24.13 exactly.
2. `scripts/release.sh`: build, SBOMs and sums, unsigned. Keep a copy of
   the sums.
3. `tools/sizegate budget.txt dist/`: 16 MiB per sumi binary, 20 MiB per
   sumi-glass binary.
4. `scripts/release.sh` again, with `SUMI_SIGNING_KEY` and
   `REQUIRE_SIGNATURE=1`. This run rebuilds, signs, and checks the
   signature against `keys/sumi.pub`, then diffs the sums against step 2's
   copy.
5. `gh release create` with everything in `dist/`, and the notes from
   `docs/releases/<tag>.md`.

Any failed step stops the release before anything is published.

## One-time setup (the maintainer)

These need you, not CI:

1. **Make the release key** on a machine you trust:

       go run ./tools/sign -G -p keys/sumi.pub -s sumi.sec -c "sumi release key"

2. **Commit `keys/sumi.pub`.** Mention its fingerprint, the base64 line,
   anywhere else people might look, such as a profile or the release
   announcement.
3. **Store the secret.** Put the whole of `sumi.sec`, both lines, in the
   repository secret `SUMI_SIGNING_KEY`. Keep an offline copy, then delete
   the file. The key has no passphrase (like `signify -n`), because the
   standard library has no bcrypt_pbkdf; the secret store protects it
   instead.
4. **License.** sumi is MIT (`LICENSE`); sumi's line in `sbom.txt` names
   it and the repository, https://github.com/scottdef/go-sumi.
5. **Apply `infra/github.tf`** (`cd infra`, then
   `GITHUB_TOKEN=$(gh auth token) terraform apply`). It manages the
   repository, the `budget` label that CI's alerts use, and protection on
   `main`, which requires CI's `build` job. The repository was made on
   GitHub first, so it was brought in once with
   `terraform import github_repository.sumi go-sumi`. The state stays
   local and out of git.

**If the key leaks:** make a new pair, commit the new `keys/sumi.pub` with
a note naming the old key's base64 line as revoked, replace the secret, and
re-sign the releases you still support.

## Cutting a release

    scripts/verify.sh                       # green on the commit to tag
    # docs/releases/vX.Y.Z.md written; docs/CHECKLIST.md run in two browsers
    git tag -s vX.Y.Z -m "sumi vX.Y.Z"      # or -a, unsigned
    git push origin vX.Y.Z

To rehearse locally, without the real key:

    go run ./tools/sign -G -p /tmp/t.pub -s /tmp/t.sec
    VERSION=vX.Y.Z SIGN_KEY_FILE=/tmp/t.sec SIGN_PUB=/tmp/t.pub scripts/release.sh

## Checking a release (anyone)

Get `keys/sumi.pub` from the repository itself. A copy on the release page
proves nothing, since whoever can change the release can change the files
beside it. Then do one of these:

    signify -V -p sumi.pub -m SHA256SUMS && sha256sum -c --ignore-missing SHA256SUMS

    go run ./tools/sign -C -p keys/sumi.pub -x SHA256SUMS.sig      # signature, then every file

To rebuild a release yourself and compare:

    git checkout vX.Y.Z && VERSION=vX.Y.Z scripts/release.sh && diff SHA256SUMS dist/SHA256SUMS
