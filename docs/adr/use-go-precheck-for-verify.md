# Use a Go Pre-Check for Diagram Verification

## Status

Accepted. Supersedes [the two-layer verify ADR](use-go-precheck-and-embedded-spa-for-verify.md).

## Context

Agent-authored `.excalidraw` JSON can fail silently: bad fractional indices
like `"1"`, `"2"` render initially yet freeze Excalidraw UI editing. Agents
need a fast check after editing a saved file and before writing a proposed
scene. Layout and font quality is a visual question that `render` answers
better than a second, browser-dependent verifier.

## Decision

`excaly verify <file|->` runs only the offline, read-only Go pre-check on a
saved file or on a complete scene read from stdin (`-`). It needs no session,
browser, or temporary file. It checks structure: JSON object shape, `elements`
array, unique non-empty IDs, finite geometry, and fractional-index syntax and
order. It makes no browser or layout guarantee; review visual quality with
`excaly render`.

## Consequences

- Zero Go schema duplication; works in hooks, CI, and before any write.
- Exit status separates findings (1) from usage and I/O failures (2).
- Overflow, overlaps, and binding checks are left to visual review.
