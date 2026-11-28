# Use Biome and `tsc` for Frontend Checks

## Status

Accepted

## Context

The `web/` app needs formatting, linting, and type checks. Separate formatter,
linter, and plugin packages add many dependencies and config files to keep in
sync.

## Decision

Enforce formatting and linting in `web/` with Biome, configured in
`web/biome.json`. Enforce strict type checking with `tsc --noEmit`.

## Consequences

- One fast tool replacing ESLint, Prettier, and plugin chains, with minimal
  config and fast CI.
- Gives up niche ESLint-only plugins.
