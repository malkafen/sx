# Rules for contributors and coding agents

- **English only** in the repository: code, comments, docs, commit messages, PRs, releases.
- **Short pull requests only.** One topic per PR, small diff, branch from `main`; no direct
  pushes to `main`. Merge after CI is green.
- **README in the same PR.** Any user-visible change (keys, flags, behaviour, install) updates
  `README.md` in the same PR; design changes also update `PLAN.md`.
- **Release after every user-visible merge.** Bump the semver tag on `main`
  (`git tag vX.Y.Z && git push origin vX.Y.Z`); the `release` workflow builds
  linux/darwin × amd64/arm64 archives with `checksums.txt` and publishes the GitHub release.
  Check that the assets are downloadable.
- **Checks before a PR:** `gofmt -l .` is empty, `go vet ./...`, `go test ./...`; for changes
  in connecting, askpass or the TUI also `make it` (Docker).
- Without a local Go use the Docker form from `PLAN.md` ("Build and test").
- **No personal data, ever.** Before every merge check the diff and commit metadata: no real
  IPs, host or user names, home paths, e-mails, tokens or passwords. Use placeholders:
  `192.0.2.x` / `198.51.100.x` / `203.0.113.x` / `10.x`, `example.com`, users `user`, `deploy`.
  Commit as the GitHub noreply address. CI runs `scripts/check-private.sh`; run it locally too.
- Merges are rebase merges (one commit per short PR), so the commit author stays the noreply
  address. `gh` reads its token from `GH_TOKEN`; never commit or print it.
- Screenshot: `docs/screenshot.tape` (VHS) on placeholder data from `docs/demo.sh`;
  regenerate it when the main screen changes.
