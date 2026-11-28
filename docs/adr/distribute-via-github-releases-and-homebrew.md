# Distribute via GitHub Releases and Homebrew Tap

## Status

Accepted

## Context

Users need an install path that includes the built frontend. `go install`
builds only the Go code and skips the Vite and pnpm build, so it cannot be the
main install path.

## Decision

Distribute prebuilt binaries through GitHub Releases and a Homebrew tap,
`dbrmbota/homebrew-tap`, which GoReleaser updates. Do not make `go install` a
primary distribution path.

## Consequences

- Simple installation on macOS and Linux, with `brew install
  dbrmbota/tap/excaly` or a direct download.
- Requires maintaining the `dbrmbota/homebrew-tap` repository and a release
  token secret.
