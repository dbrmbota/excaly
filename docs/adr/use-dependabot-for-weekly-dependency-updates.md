# Use GitHub Dependabot for Weekly Grouped Dependency Updates

## Status

Accepted

## Context

Go modules, frontend packages such as `@excalidraw/excalidraw`, and CI actions
all need regular updates for fixes and security patches. Manual updates are
easy to forget, and one pull request per dependency creates noise.

## Decision

Enable `.github/dependabot.yml` with weekly, grouped pull requests for Go
modules (`gomod`), frontend pnpm dependencies (`npm` in `web/`), and GitHub
Actions (`github-actions`).

## Consequences

- Keeps Go modules, frontend packages, and CI actions patched, with low
  pull request noise and no external services.
- Adds a small weekly review routine.
