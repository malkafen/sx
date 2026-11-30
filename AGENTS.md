# Rules for contributors and coding agents

- **English only** in the repository: code, comments, docs, commit messages, PRs, releases.
- **Short pull requests only.** One topic per PR, small diff, branch from `main`; no direct
  pushes to `main`. Squash-merge after CI is green.
- **README in the same PR.** Any user-visible change (keys, flags, behaviour, install) updates
  `README.md` in the same PR; design changes also update `PLAN.md`.
- **Release after every user-visible merge.** Bump the semver tag on `main`
  (`git tag vX.Y.Z && git push origin vX.Y.Z`); the `release` workflow builds
  linux/darwin × amd64/arm64 archives with `checksums.txt` and publishes the GitHub release.
  Check that the assets are downloadable.
- **Checks before a PR:** `gofmt -l .` is empty, `go vet ./...`, `go test ./...`; for changes
  in connecting, askpass or the TUI also `make it` (Docker).
- Without a local Go use the Docker form from `PLAN.md` ("Build and test").
- Secrets: never commit tokens or passwords. The maintainer's GitHub token for `gh` is
  a token from your local secret store (`GH_TOKEN`); never commit it
  or print it.
