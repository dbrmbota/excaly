# Adopt Conventional Commits

## Status

Accepted

## Context

Commit messages and pull request titles need one consistent format. A
consistent format keeps the git history readable and lets release notes be
generated from it.

## Decision

Use Conventional Commits types (`feat:`, `fix:`, `docs:`, `refactor:`,
`test:`, `chore:`, `ci:`, `build:`) for commit messages and for squash-merged
pull request titles.

## Consequences

- Readable git history, and GoReleaser can group the changelog automatically.
- Requires minor commit-message discipline.
