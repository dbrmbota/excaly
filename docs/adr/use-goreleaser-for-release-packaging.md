# Use GoReleaser for Release Packaging

## Status

Accepted

## Context

Each release must ship static binaries for macOS and Linux that embed the
current frontend. Building every target by hand is error-prone, and a release
could ship stale embedded assets if the web build is skipped.

## Decision

Configure `.goreleaser.yaml` to build static binaries (`CGO_ENABLED=0`) for
`darwin` and `linux` on `amd64` and `arm64`. In `before.hooks`, run
`pnpm --dir web install --frozen-lockfile` and then `just build-web`, so
frontend build commands live only in the `justfile`. Inject `version`, `commit`,
and `date` with `-ldflags`. Produce `.tar.gz` archives, SHA-256 checksums, and
categorized changelogs.

## Consequences

- Standard cross-platform packaging, and every release embeds fresh, locked
  frontend assets.
- Release CI must install `just`.
- Adds GoReleaser configuration to maintain.
