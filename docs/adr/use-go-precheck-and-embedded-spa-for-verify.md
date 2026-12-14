# Combine a Go Pre-Check and the Embedded SPA for Diagram Verification

## Status

Superseded by [use-go-precheck-for-verify.md](use-go-precheck-for-verify.md)

## Context

Agent-authored `.excalidraw` JSON can fail silently: bad fractional indices like
`"1"`, `"2"` render initially yet freeze Excalidraw UI editing, while overflow
and overlaps need real font metrics. Duplicating Excalidraw's full schema and
layout engine in Go would drift as the SDK evolves.

## Decision

Split `excaly verify` into two layers. First, run a ~80–120 LOC schema-agnostic
Go pre-check for JSON object shape, `elements` array, unique non-empty IDs,
finite geometry, and rocicorp base-62 fractional-index syntax and strict order
(omitted or `null` indices stay valid). Second, unless `--offline` is set, run a
`verify` job on the SPA runner (`render-diagrams-with-embedded-spa.md`): call
`restore()` (`repairBindings`, `refreshDimensions`), check invisible elements,
measure Excalifont overflow, and run 2D spatial checks (overlaps, broken or
crossing arrows, outliers). Without a tab or Chromium, return pre-check results
with a warning.

## Consequences

- Zero Go schema duplication while catching UI-freezing index bugs offline.
- Overflow and binding checks match the exact bundled Excalidraw SDK and fonts.
- Full spatial and font checks still need a live tab or local Chromium.
