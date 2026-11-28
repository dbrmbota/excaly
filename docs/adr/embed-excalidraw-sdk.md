# Embed the Excalidraw SDK Instead of Self-Hosting `excalidraw-app`

## Status

Accepted

## Context

`excaly` needs the full Excalidraw editor, but not its hosted app or
collaboration features. Self-hosting `excalidraw-app` or `excalidraw-room`
would bring cloud and room machinery that the tool does not use.

## Decision

Embed `@excalidraw/excalidraw` directly as the editor surface. Implement
persistence and file sync in `excaly`. Do not self-host `excalidraw-app` or
`excalidraw-room`.

## Consequences

- Gives the full editor UI and imperative API (`onChange`, `updateScene`,
  `restore`, `initialData`) without unused room or cloud code.
- `excaly` owns persistence, CSS import, viewport sizing, and sync state.
