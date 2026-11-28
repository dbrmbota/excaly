# Guard Against Invalid and Partial Disk Writes

## Status

Accepted

## Context

Agents and editors often rewrite a file in place, which fires several write
events. An LLM can also write invalid JSON. Reading a half-written file, or
letting the browser save over it, would silently lose the agent's work.

## Decision

The server waits 50–100 ms after the last change event before reading. It bumps
the server revision on every disk change, valid or invalid. If JSON parsing or
`restore()` fails, it broadcasts an invalid-disk state over SSE. The browser
keeps the last valid scene with an error banner and blocks automatic writes
until the disk is valid again or the user triggers an explicit force-overwrite.

## Consequences

- A half-written or invalid file never replaces the canvas, and no save silently
  overwrites it.
- The browser gains one UI state: the invalid-disk banner.
- Force-overwrite discards the invalid disk content, so it needs an explicit
  user action.
