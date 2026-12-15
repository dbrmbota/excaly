# Store Canvas Notes in a Decoupled State Sidecar

## Status

Accepted

## Context

Humans reviewing an agent's diagram need element-anchored notes and verdicts
without adding proprietary fields to `.excalidraw` files, breaking
`excalidraw.com` compatibility, dirtying `git diff`, or risking regressions in
scene sync (`persist-only-user-diagram-changes.md`).

## Decision

Store notes in an atomic JSON sidecar under
`<os.UserCacheDir()>/excaly/notes/<sha256>.json` (`EXCALY_CACHE_DIR` replaces
the cache root, or `--notes-file`), strictly bound to the canonical diagram
`filePath` with no checkpoint revision. Expose `/api/notes`,
`/api/review/submit`, SSE `event: notes`, Bearer control routes, and CLI
`notes` / `review wait`. Surface notes in Excalidraw's `Sidebar` with
`scrollToContent`, a `Done Reviewing` bar, and clipboard copy, isolated from
`SyncController`. Keep notes one-way and cleared only explicitly, never on submit.

## Consequences

- `.excalidraw` files stay standard, clean in git, and untouched by reviews.
- Zero coupling to `SyncController`, preventing spurious `PUT /api/file` writes.
- Moving a diagram orphans notes even with `--notes-file`; cache cleanup may
  remove defaults while custom paths retain their sibling `.lock` file.
