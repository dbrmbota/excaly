# Store One Atomic Decision per Unnumbered ADR

## Status

Accepted

## Context

Several people and agents may add decisions in parallel. Numbered files cause
merge conflicts, and a hand-kept index goes stale. Each decision must also be
easy to find and to supersede on its own.

## Decision

Record architectural decisions under `docs/adr/` using `docs/templates/adr.md`.
Keep one atomic decision per file, named with an unnumbered, decision-describing
kebab-case slug (for example, `support-macos-and-linux.md`). Keep each ADR
concise, at about 20 lines and never more than 30. Do not add a manual index
file.

## Consequences

- Filenames act as a self-maintaining index and avoid sequence-number merge
  conflicts.
- One decision can be superseded cleanly without touching the others.
- Chronological order relies on git history.
