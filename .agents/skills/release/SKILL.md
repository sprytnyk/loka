---
name: release
description: Ship a Loka version with a signed tag, GitHub Actions builds, locally signed checksums and a GitHub release.
---

# Release Loka

Use `$release` or `$release 0.3.1`. Follow the user's permissions for commits,
pushes, GitHub access, downloads and publication. Stop on a failed check or
rejected push. Never move a published tag.

## Prepare the version

- Check `git status --short --branch` on `main`. Confirm that `main` includes
  the latest `origin/main`. Commit approved changes separately. Keep unrelated
  work, `AGENTS.md`, secrets and `dist/` out of the release.
- Find the previous tag with `git describe --tags --abbrev=0`. Review the
  commits since then and check [README.md](../../../README.md) against changes
  to commands, flags and behaviour. Run `shellcheck scripts/build-release.sh`
  if the build script changed.
- Use the requested version or explain the next semantic version. Before 1.0,
  bump the minor version for new features, major UI redesigns or breaking
  changes (`!` or `BREAKING CHANGE`). Review the changes themselves even when
  the commit type is `style`. Bump the patch version for all other changes.
  Use `0.2.0` for the first release. Replace `X.Y.Z` throughout and confirm
  that `vX.Y.Z` is unused.
- Require a clean tracked tree and good signatures (`G`) in
  `git log --format='%h %G? %s' PREVIOUS_TAG..HEAD`. For the first release,
  check `origin/main..HEAD`. Ask before rewriting any commit.

## Verify main and sign the tag

Loka gets its version from the tag. Verify the tip of `main` against primary
key `0xC00C0F0D647BD3C6` and push any unpublished commits.

```sh
git verify-commit HEAD
git push origin main
```

Check the **Go** run for this exact commit on `main`. Wait for lint, race
tests, cross-builds and vulnerability checks to pass. Confirm that `HEAD`
still matches the checked commit and tag it directly. Replace `SUMMARY`
with a short description of the release.

```sh
git tag -s -u '0x5CAFBA6459067347!' -m 'vX.Y.Z' -m 'SUMMARY' vX.Y.Z HEAD
git verify-tag vX.Y.Z
```

Confirm the tag signature belongs to the same primary key before pushing.

```sh
git push origin refs/tags/vX.Y.Z
```

## Verify and sign the CI build

Use the successful **Release builds** run triggered by the tag push. Match
its commit to `git rev-parse HEAD`. A manual run is for rehearsal only.
[The workflow](../../../.github/workflows/release.yml) already tests Loka,
builds the archives and checks the Linux binary's version and help.

Replace `RUN_ID` with that run's ID. Download into a new directory. Stop if
it already exists. Never run the downloaded binaries.

```sh
gh run download RUN_ID -n loka_X.Y.Z -D dist/vX.Y.Z
cd dist/vX.Y.Z
```

Expect only the four archives below and `SHA256SUMS`, all regular files.
Recompute the checksums in the build script's order. Sign only if the
entire list matches. Verify the signature against the same primary key.

```bash
set -o pipefail
sha256sum loka_X.Y.Z_darwin_amd64.tar.gz loka_X.Y.Z_darwin_arm64.tar.gz \
  loka_X.Y.Z_linux_amd64.tar.gz loka_X.Y.Z_windows_amd64.zip |
  diff - SHA256SUMS &&
  gpg --local-user 0x5CAFBA6459067347 --armor --detach-sign SHA256SUMS &&
  gpg --verify SHA256SUMS.asc SHA256SUMS
```

## Publish

Write `RELEASE_NOTES.md` in `dist/vX.Y.Z`. Summarize changes since the
previous tag, leading with breaking changes and what users need to do.
Cover new features, fixes and removals. Name the Go version if it changed.
Include the [download verification command](../../../README.md#install)
and a link to `https://github.com/sprytnyk/loka/compare/PREVIOUS_TAG...vX.Y.Z`
unless this is the first release.

If the user hasn't chosen, ask whether to publish, save a draft or leave
publication to them. For the last option, show the notes and stop.
Otherwise run this from `dist/vX.Y.Z`, adding `--draft` for a draft.

```sh
gh release create vX.Y.Z --verify-tag --title 'loka vX.Y.Z' \
  --notes-file RELEASE_NOTES.md ./*.tar.gz ./*.zip SHA256SUMS SHA256SUMS.asc
gh release view vX.Y.Z --json url,isDraft,assets
```

Check the draft status and all six assets. Report the URL, version, commit,
CI result, signature and checksum checks, local directory and any skipped steps.
