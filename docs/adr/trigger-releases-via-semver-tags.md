# Trigger Releases via Manual SemVer Tags

## Status

Accepted

## Context

A release should happen only when a maintainer decides it is ready, and its
version should be chosen by that maintainer. Automated release pull requests
were considered and not chosen, because they add automation the project does
not need yet.

## Decision

Trigger `.github/workflows/release.yml` on SemVer tag pushes (`v*.*.*`). The
workflow runs the verification checks before it invokes GoReleaser, which
publishes the GitHub Release and updates `dbrmbota/homebrew-tap`.

## Consequences

- Release control is explicit, simple, and predictable.
- Maintainers create version bumps and tags by hand, not through automated
  release pull requests.
