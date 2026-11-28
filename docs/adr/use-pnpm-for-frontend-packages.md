# Use pnpm for Frontend Package Management

## Status

Accepted

## Context

The `web/` app has many dependencies. Installs must be fast and reproducible
on developer machines and in CI.

## Decision

Manage all `web/` dependencies and scripts with `pnpm`, and commit
`web/pnpm-lock.yaml`.

## Consequences

- Fast installs, strict dependency isolation, and first-class GitHub Actions
  caching.
- Requires `pnpm` to be installed locally and in CI.
