# Rules for contributors and coding agents

- **English only** in the repository: code, comments, docs, commit messages, PRs, releases.
- **Comments only for what the code cannot say.** No comments that retell the code, and no
 history (what changed, what it replaced, why it was fixed): that is in git. Comment only:
 - constraints and invariants the code does not show, e.g. "do not clear the screen before
   redrawing, the terminal flickers", "the order of these escape sequences matters for tmux";
   without one a reader takes the odd code for a mistake and "simplifies" it;
 - behaviour of external systems: library bugs, specific terminals, links to the spec;
 - doc comments on the package and on exported Go symbols: the API contract, so the purpose
   is clear without reading the implementation.
 Remove every other comment.
- **Short, clear error messages.** One line that says what is wrong and, if not obvious, the
 fix, like `sx: --json goes with -l`. No explanations or examples in the message: details
 belong in the usage text and `README.md`.
- **Short pull requests only.** One topic per PR, small diff, branch from `main`; no direct
  pushes to `main`. Merge after CI is green.
- **Docs in the same PR.** Any user-visible change (keys, flags, behaviour, install) updates
  `README.md` or the page in `docs/` in the same PR; design changes also update `PLAN.md`.
- **Changelog in the same PR.** Any user-visible change adds a line under `## [Unreleased]` in
  `CHANGELOG.md`.
- **Releases collect merges; do not tag after every merge.** When and how to release:
  `docs/releasing.md`. A `vX.Y.Z` tag on `main` makes the `release` workflow build
  linux/darwin × amd64/arm64 archives with `checksums.txt`, publish the GitHub release with the
  changelog section as notes and update the formula in `malkafen/homebrew-tap` (deploy key in
  secret `HOMEBREW_TAP_KEY`); `vX.Y.Z-rc.N` tags are prereleases and skip the tap. Check that
  the assets are downloadable.
- **Checks before a PR:** `gofmt -l .` is empty, `go vet ./...`, `go test ./...`; for changes
  in connecting, askpass or the TUI also `make it` (Docker).
- Without a local Go use the Docker form from `PLAN.md` ("Build and test").
- **No personal data, ever.** Before every merge check the diff: no real
  IPs, host or user names, home paths, e-mails, tokens or passwords. Use placeholders:
  `192.0.2.x` / `198.51.100.x` / `203.0.113.x` / `10.x`, `example.com`, users `user`, `deploy`.
  CI runs `scripts/check-private.sh`; run it locally too.
- Merges are rebase merges (one commit per short PR). `gh` reads its token from `GH_TOKEN`; never commit or print it.
- Demo: `docs/demo.gif` from `docs/demo/unison.tape` and `docs/demo/console.tape` (VHS), with
 the captions of `docs/demo/captions`, recorded by `docs/demo/record.sh`
 against throwaway sshd containers (`*.sx.internal`); regenerate it when the main screens change.
