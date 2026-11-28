# Persist Only User Diagram Changes to Disk

## Status

Accepted

## Context

`updateScene()` echoes normalized JSON back through `onChange`. Saving on every
change would rewrite agent-edited files in normalized form, which breaks agents'
file-edit tools. Scrolling, zooming, and selecting would flood `git diff`. Server
echo suppression and the revision guard do not prevent these writes.

## Decision

The browser keeps a baseline of the last scene loaded from or saved to disk. It
holds `hashElementsVersion(elements)` and the four appState keys exported by
`serializeAsJSON(..., "local")`: `viewBackgroundColor`, `gridSize`, `gridStep`,
and `gridModeEnabled`. Update the baseline after every post-`restore()` load and
every successful save. Send a debounced `PUT /api/file` only when the current
state differs from the baseline. Never persist ephemeral keys such as `scrollX`,
`scrollY`, `zoom`, or `selectedElementIds`.

## Consequences

- An agent's edit causes zero browser writes, so `git diff` shows only real
  changes.
- Pure view changes never dirty the file.
- A baseline that is not updated on every load path causes spurious writes.
