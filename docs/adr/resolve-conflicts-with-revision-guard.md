# Resolve Concurrent Edit Conflicts with a Revision Guard

## Status

Accepted

## Context

A human and an AI agent take turns editing the same file. Without a guard, a
stale browser save could silently overwrite the agent's change. Per-element
last-write-wins was considered, but it is more complex than this flow needs.

## Decision

Use an optimistic, server-side monotonic revision guard. `PUT /api/file` sends
`baseRevision`. A stale write returns `409 Conflict` with the latest valid
scene. If the disk currently fails parsing, the `409` carries the invalid-disk
state instead, as defined in `guard-against-invalid-and-partial-disk-writes.md`.
On a valid scene, the browser reloads it with `restore()` and `updateScene()`
and shows a subtle notice. The browser saves only when the rules in
`persist-only-user-diagram-changes.md` say the scene changed.

## Consequences

- Predictable turn-taking that prevents silent overwrites between human and
  agent.
- The `409` rule matches the invalid-disk rule, so the browser never loads a
  broken scene.
- An in-flight browser edit can be lost if the disk changes during the debounce
  window.
