# Rules for contributors and coding agents

- **English only** in the repository: code, comments, docs, commit messages, PRs, releases.
- **Use proven, maintained Go libraries.** Prefer the Go standard library and existing
  OpenSSH tools. When adding or updating modules, choose the latest compatible stable
  releases. Check upstream support, release notes and security advisories for direct and
  transitive changes. Do not introduce unsupported versions, deprecated APIs or prereleases.
  Explain the module and version choice in the PR. Prefer v1 or later and assess API
  stability for any v0 module.
  Review `go.mod`, `go.sum` and `go mod graph`, then run `go mod verify`.
- **Comments only for what the code cannot say.** No comments that retell the code, and no
 history (what changed, what it replaced, why it was fixed): that is in git. Comment only:
 - constraints and invariants the code does not show, e.g. "do not clear the screen before
   redrawing, the terminal flickers", "the order of these escape sequences matters for tmux";
   without one a reader takes the odd code for a mistake and "simplifies" it;
 - behaviour of external systems: library bugs, specific terminals, links to the spec;
 - doc comments on the package and on exported Go symbols: the API contract, so the purpose
   is clear without reading the implementation.
 Remove every other comment.
- **Keep files and functions small.** Split code by responsibility before it grows past the limit,
  in new code and in code you change:

  | Metric | Aim for | Refactor above |
  |---|---:|---:|
  | Lines in a file | 100-300 | 500 |
  | Functions in a file | 5-15 | 20 |
  | Lines in a function | 5-30 | 50 |
  | Parameters | 1-3 | 5 |
  | Results | 1-2 | 3 |
  | Nesting | 1-2 | 3 |
  | Cyclomatic complexity | 1-7 | 10 |

  - Priorities: stability, correctness, simple maintenance, readability, then the metrics. No
    splitting or abstractions only to meet a number; flat `switch` tables, exported signatures and
    risky code may stay above it, with the reason in the PR. Scope any such exception in
    `scripts/metrics` to the specific file, symbol, metric and maximum.
  - `make metrics` checks the "Refactor above" column on Go sources for all platforms. It skips
    generated and third-party code, including local `.gomodcache` directories.
    Count physical lines and named functions per file.
    Measure functions with Go bodies, including literals separately. Exclude method receivers.
    Nesting counts enclosing `if`, loops, `switch` and `select` statements. An `if` and its
    `else if` branches share one nesting level. Complexity starts at one and adds one per
    `if` (including each `else if`), loop, non-default case, `&&` or `||`.
  - Test files and functions in `*_test.go` may be longer. For the other limits CI rejects new
    or increased violations against the PR base, matched by file, symbol and metric. Match
    literals by enclosing function and call or assignment, including the subtest name
    expression for `t.Run`. Use source order to distinguish repeated matches.
  - Do not add to a file or function above the limit: put new code in a file of its own.
  - A refactoring keeps behaviour, including error texts and the order of side effects. Cover the
    code with tests first, move declarations unchanged in one PR and rewrite them in another.
  - Open stacked PRs one at a time, each from the current `main`: a rebase merge rewrites the
    commits below the others.
- **Short, clear error messages.** One line that says what is wrong and, if not obvious, the
 fix, like `sx: --json goes with -l`. No explanations or examples in the message: details
 belong in the usage text and `README.md`.
- **Short pull requests only.** Branch from `main` for one independently testable change.
  Aim for 100-150 changed lines. CI rejects a PR above 300 added and deleted lines
  combined or 8 changed files. Tests and docs count. Binary files count toward the file
  limit only. Split larger work into separate PRs before coding.
  Stage new files and run `scripts/check-pr-size.sh` against the latest `origin/main`
  before pushing. No direct pushes to `main`. Merge after CI is green.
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
- **Checks before a PR:** Run `make metrics`, `go vet ./...` and `go test ./...`. Check that
  `gofmt -l .` is empty. For changes in connecting, askpass or the TUI also run `make it` (Docker).
- Without a local Go use the Docker form from `PLAN.md` ("Build and test").
- **No personal data, ever.** Before every merge check the diff: no real
  IPs, host or user names, home paths, e-mails, tokens or passwords. Use placeholders:
  `192.0.2.x` / `198.51.100.x` / `203.0.113.x` / `10.x`, `example.com`, users `user`, `deploy`.
  CI runs `scripts/check-private.sh`; run it locally too.
- Merges are rebase merges (one commit per short PR). `gh` reads its token from `GH_TOKEN`; never commit or print it.
- Demo: `docs/demo.gif` from `docs/demo/unison.tape` and `docs/demo/console.tape` (VHS), with
 the captions of `docs/demo/captions`, recorded by `docs/demo/record.sh`
 against throwaway sshd containers (`*.sx.internal`); regenerate it when the main screens change.
