# Fixing Go vulnerabilities

CI's `staticcheck and govulncheck` step (`.github/workflows/ci.yml`) and
`just lint` run `govulncheck@v1.9.0 ./...`. This page covers what to do when
it fails.

## Reading the report

Run it locally with the full detail:

```sh
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 -show verbose ./...
```

The report has three sections, and only the first one fails the build
(exit status 3):

| Section | Meaning | Action |
| --- | --- | --- |
| **Symbol Results** | Our code can reach the vulnerable function. The trace shows the path, e.g. `role.Fetch calls http.Client.Do`. | Fix it now: CI is red until it's gone. |
| **Package Results** | We import the vulnerable package but never reach the vulnerable function. | Bump the dependency when a tagged fix exists. |
| **Module Results** | A module we require has the bug, but we don't import that package. | Same as Package Results, with less urgency. |

Each entry gives its ID (`GO-YYYY-NNNN`, details at
`https://pkg.go.dev/vuln/<ID>`), the version we have (*Found in*) and the
first fixed version (*Fixed in*).

## Standard library (`Found in: net/http@go1.x.y`)

The fix is a newer Go toolchain. The version is pinned in three places, and
everything else follows `go.mod`:

1. **`go.mod`:** change the `go` line to the fixed version, e.g.
   `go 1.27.4`. CI and the release workflow install the toolchain from this
   line (`go-version-file: go.mod`). Locally, the `go` command downloads it
   on demand (`GOTOOLCHAIN=auto`, the default).
2. **`container/Dockerfile`** and **`justfile`** (`test-linux`) both pin the
   `golang:<version>-bookworm` image by tag *and* digest. Bump both. Get the
   new digest with:

   ```sh
   docker buildx imagetools inspect golang:1.27.4-bookworm | grep '^Digest:'
   ```

   Use the index digest it prints, which covers every platform, not the
   digest of a single-platform manifest.
3. **Docs:** update the minimum Go version in `README.md` (install from
   source) and `sandbox/README.md`.

Then check for leftovers and verify:

```sh
grep -rn '1\.27\.3' . --exclude-dir=.git --exclude-dir=bin --exclude-dir=dist
go version          # should print the new version inside the repo
go mod tidy         # should change nothing beyond the go line
just check
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
```

Release binaries contain the standard library, so a Go version bump fixes
users only once a new release ships. A vulnerability listed under Symbol
Results is a reason to cut a patch release.

## Dependencies (`Found in: github.com/x/y@v1.2.3`)

1. Find out why the module is in the build:
   `go mod why -m github.com/x/y`. Often it's a dependency of a dependency.
2. Bump it to the fixed version, at an exact version (never `@latest`):

   ```sh
   go get github.com/x/y@v1.2.4
   go mod tidy
   ```

   If it's an indirect dependency, bumping the direct dependency that pulls
   it in is usually cleaner, when a release of that dependency includes the
   fix.
3. **Pseudo-versions.** Sometimes *Fixed in* is a pseudo-version
   (`v1.5.4-0.20240701034025-d67f41855da4`), meaning there's no tagged
   release yet. If the entry is under Symbol Results, pinning the
   pseudo-version is acceptable: put the commit in the PR description. If
   it's only under Package or Module Results, wait for a tag.
4. Commit `go.mod` and `go.sum` together, then run `just check` and
   govulncheck again.

## When there's no fix yet

If the vulnerability is under Symbol Results and there's no fixed version:

- Read the trace. If the path is real, remove or guard the call, or
  replace the dependency.
- If the path can't happen in practice (e.g. a server-side bug in a package
  we only use as a client), write that down in the issue and in
  [the threat model](threat-model.md). Don't switch govulncheck off in CI.
  Re-check when the fix lands.

## Keeping the scanner current

govulncheck reads the live vulnerability database, so a pinned version still
finds new entries. Bump the pinned version in `ci.yml` and `justfile`
together, as you would any other tool (see `staticcheck` beside it).

## Known, not called (as of 2026-11-30, Go 1.27.4)

These show up under Package/Module Results and don't fail CI:

| ID | Module | Why it's here | Fix available |
| --- | --- | --- | --- |
| GO-2026-6278 | `github.com/gorilla/websocket@v1.5.3` | Through `google.golang.org/genai` (Gemini provider). | Pseudo-version only. Wait for a tag, or a genai release that bumps it. |
| GO-2026-5932 | `golang.org/x/crypto@v0.58.0` (`openpgp`) | We don't import `openpgp`. | Pseudo-version only. Take the next tagged `x/crypto`. |
