# Use GitHub Dependabot for Weekly Grouped Dependency Updates

## Status

Accepted

## Context

Go modules, JavaScript packages (`web/` and `e2e/`), and GitHub Actions
workflows need regular updates for bug fixes and security patches. Manual
updates are easy to forget, per-package pull requests create noise, and
adopting newly published releases immediately increases supply-chain risk.

## Decision

Configure `.github/dependabot.yml` with weekly grouped pull requests for Go
modules (`gomod`), pnpm packages (`npm` in `web/` and `e2e/`), and GitHub
Actions (`github-actions`). Group minor and patch updates while keeping major
Go and npm updates separate, group all GitHub Actions updates, apply a 7-day
cooldown to version updates (security updates remain immediate), and prefix
commits with `chore` or `ci` so dependency bumps stay out of release notes.

## Consequences

- Keeps Go, frontend, E2E, and CI dependencies patched with low pull request
  noise, a 7-day supply-chain buffer, and no external services.
- Adds a small weekly review routine; tool pins outside manifests stay manual.
