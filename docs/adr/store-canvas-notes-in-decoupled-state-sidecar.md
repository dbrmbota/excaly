# Store Canvas Notes in a Decoupled State Sidecar

## Status

Accepted

## Context

Humans reviewing an agent's diagram need element-anchored notes and verdicts
without adding proprietary fields to `.excalidraw` files, breaking
`excalidraw.com` compatibility, dirtying `git diff`, or risking regressions in
scene sync (`persist-only-user-diagram-changes.md`).

## Decision

Store notes in an atomic JSON sidecar at
`$XDG_STATE_HOME/excaly/notes/<sha256>.json` (fallback
`~/.local/state/excaly/notes/`, or `--notes-file`), keyed by canonical path
with a checkpoint revision. Expose `/api/notes`, `/api/review/submit`, SSE
`event: notes`, Bearer `POST /api/control/review/wait`, and CLI `notes` /
`review wait`. Surface notes in Excalidraw's built-in `Sidebar` with
`scrollToContent` focus, a `Done Reviewing` verdict bar, and clipboard copy,
isolated from `SyncController`. Keep notes one-way (human to agent) without
bidirectional reply threading.

## Consequences

- `.excalidraw` files stay standard, clean in git, and untouched by reviews.
- Zero coupling to `SyncController`, preventing spurious `PUT /api/file` writes.
- Renaming or moving a diagram orphans its sidecar unless `--notes-file` is set.
