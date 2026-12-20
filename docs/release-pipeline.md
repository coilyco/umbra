# Release pipeline, lint config, and the mark

Development and every release build are on GitHub Actions (COI-2945, COI-3134), where the Go module is fetched from.

## The release train

[`goreleaser.yml`](../.github/workflows/goreleaser.yml) runs on every push to `main`. Its `gate` job runs vet, build, race test, godoc-current, mod tidy, golangci-lint and govulncheck. Its `release` job then applies the automatic minor bump, creates the tag, and runs GoReleaser from [`.goreleaser.yaml`](../.goreleaser.yaml). govulncheck and the release build use the newest stable Go, because a standard-library fix ships only in it. Releases queue one at a time. Re-running a failed release reuses the tag on its commit, and a run whose commit a newer release already carries is skipped.

GoReleaser publishes the GitHub release, the Homebrew cask in `coilyco/homebrew-tap`, and the Scoop manifest in `coilyco/scoop-bucket`, using a coilyco-ops App token. The asset names `umbra-<os>-<arch>[.exe]` and `SHA256SUMS` are what consumers fetch by URL. The Windows zips exist for Scoop.

**Install check.** [`install-check.yml`](../.github/workflows/install-check.yml) runs daily and on any change to the README or quickstart. It runs [`scripts/install-check.sh`](../scripts/install-check.sh), which follows the README install and `guides/quickstart.md` in an empty directory on Ubuntu and macOS Homebrew, the raw release binary in a `golang` container, and Scoop on Windows. A failed scheduled run alerts Sentry.

**Rehearsal.** Tag `vX.Y.Z-rc.N`, with `vX.Y.Z` the latest release, to run GoReleaser as a prerelease that leaves the tap and bucket alone. `just release-snapshot` builds the same artifacts locally.

## golangci config notes

`.golangci.yaml` is adopted from the cli-* family and leans on cyclomatic-complexity checks, because these packages are security boundaries or wire-protocol layers where tangled branchy code is where the bugs live.

- **G204** fires on every `exec.CommandContext` even with argv properly constructed. Argv validation happens at the umbra policy layer, and refusing it here would defeat the point of the wrappers.
- **G301/G302/G304/G306** file permissions are managed deliberately per call site, so the per-site choice is trusted over a blanket rule.
- Generated files and tests relax complexity and a few correctness linters: mechanical or long table-driven code is fine.
- The generated-code relaxation matches on `(^|/)internal/clitrees/` rather than `^internal/clitrees/`. In a git worktree golangci-lint reports paths prefixed with the relative hop back to the checkout, which a start-anchored pattern would miss, leaking generated-code noise into every dispatched commit.

## The mark

Four uneven strips laid over a lit opening, with a pair of tapered slits cut into the deepest one. A sibling of the coilyco org avatars, sharing their ink, mint, and lilac.

The mark says what umbra does: the strips hold the opening's whole rim and never cross its middle, because umbra guards a boundary and leaves the work inside it alone. The slits are the framework looking out from behind that boundary. Files and their canvases live in [assets/mark/README.md](../assets/mark/README.md).
