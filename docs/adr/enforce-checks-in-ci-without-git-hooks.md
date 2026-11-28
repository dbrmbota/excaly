# Enforce Quality Checks in CI Without Local Git Hooks

## Status

Accepted

## Context

Mandatory pre-commit hooks slow down work-in-progress commits, and they add
friction for coding agents. A CI gate on every pull request enforces the same
checks in one place.

## Decision

Do not install mandatory local git pre-commit hooks. Developers and coding
agents run `just check` on demand. GitHub Actions CI gates pull requests and
`main` on all checks passing.

## Consequences

- Local commits stay fast and friction-free for work-in-progress and agents.
- Style and lint errors are caught by `just check` or by PR CI, not at
  `git commit`.
