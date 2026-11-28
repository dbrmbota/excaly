# Use Strict TypeScript for the Web Frontend

## Status

Accepted

## Context

The browser app embeds `@excalidraw/excalidraw`, which ships TypeScript
definitions, and exchanges scene payloads with the Go server. Plain JavaScript
would leave these API and payload shapes unchecked at compile time.

## Decision

Write the `web/` browser application in TypeScript with `strict: true` enabled
in its compiler options.

## Consequences

- Compile-time type checks against the Excalidraw API and the sync payloads.
- Requires `tsc --noEmit` in the check tasks.
