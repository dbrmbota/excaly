# Run CI on GitHub Actions with a Linux and macOS Go Matrix

## Status

Accepted

## Context

`fsnotify` uses different backends per OS (`inotify` on Linux, `kqueue` on
macOS), and atomic rename behavior can differ too. Go tests must therefore run
on both systems. Lint, frontend, and browser jobs can run on the cheaper Linux
runners.

## Decision

Run `.github/workflows/ci.yml` on pull requests and pushes to `main`. Run the
lint and static checks (`golangci-lint`, `govulncheck`, Biome, and `tsc`),
Vitest, and Playwright end-to-end tests on `ubuntu-latest`. Run the frontend
build, `go test -race ./...`, and the binary build on a matrix of
`ubuntu-latest` and `macos-latest`.

## Consequences

- Catches OS-specific `fsnotify` and atomic rename regressions on every pull
  request.
- Keeps browser and lint jobs on fast Linux runners.
- Uses macOS runner minutes for Go tests only.
