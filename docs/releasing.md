# Releasing

`main` is always releasable, but merges are not released one by one: a release collects the
entries under `## [Unreleased]` in `CHANGELOG.md`.

## When

- **Minor** (`v0.X.0`): when `Unreleased` holds a meaningful set of features, or every 2–4 weeks
  if anything user-visible is there.
- **Patch** (`v0.X.Y`): a fix that should not wait for the next minor (crash, data loss,
  connecting broken, security).
- **Major**: after `v1.0.0`, only for incompatible changes to the public contract: command-line
  flags and exit codes, config and hosts file formats, TUI keys, `--json` output.

Before `v1.0.0` an incompatible change bumps the minor and is listed under `Changed` or
`Removed` with what users have to do.

## Changelog

Every PR with a user-visible change adds a line under `## [Unreleased]` in the matching group:
`Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`, `Security`. Write for users, not for
reviewers: what they can do now or what stopped happening.

Run `python3 test/release/install.py` after the Go tests to check version reporting
from an offline module installation and a build with a linker override.

Run `go test ./test/release` before preparing a release to check for duplicate pending notes.

## Steps

1. Optional for a minor with risky changes: tag a release candidate on `main`,
   `git tag v0.X.0-rc.1 && git push origin v0.X.0-rc.1`. The `release` workflow publishes it as a
   prerelease with generated notes and does not touch the Homebrew tap. Try it on real hosts.
2. In a PR, rename `## [Unreleased]` to `## [0.X.Y] - YYYY-MM-DD`, add an empty
   `## [Unreleased]` above it, and update the links at the bottom. Run `make it`.
3. After the merge, tag the merge commit: `git tag v0.X.Y && git push origin v0.X.Y`. The
   workflow fails before building if the changelog has no section for the version.
4. Check the release: notes taken from the changelog, four archives and `checksums.txt`
   downloadable, `Formula/sx.rb` in `malkafen/homebrew-tap` bumped, `sx --version` prints it.

The Homebrew formula needs a checksum for each of the four archives. If one is missing,
the generator stops before writing the formula. Check the archive names in `checksums.txt`
before retrying the tap update.
