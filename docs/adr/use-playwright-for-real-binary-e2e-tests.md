# Use Playwright for Real-Binary End-to-End Smoke Tests

## Status

Accepted

## Context

Unit tests cannot show that the compiled binary, file watching, SSE, and
offline fonts work together. Only a test that runs the real binary can cover
that path.

## Decision

Maintain a focused Playwright smoke suite of 3 to 5 tests, run in CI on
Chromium only. It runs against the real compiled `excaly` binary and temporary
`.excalidraw` files. It verifies browser-to-disk saves, external disk-to-browser
SSE updates, conflict reloads, and offline loading. The offline test blocks
external network (so an `esm.sh` fallback fails), asserts zero non-loopback requests, and checks
`document.fonts.check(...)` for bundled Excalifont. Tests wait with
`expect.poll`, not fixed sleeps. Conflict reloads use a test-only debounce
override (env var or flag) to stay deterministic.

## Consequences

- Guards the embedded binary, `fsnotify`, SSE, and the offline font stack end to
  end.
- Firefox and WebKit are not run in CI, so cross-engine behavior is untested.
- Adds Chromium setup to CI and a test-only hook in the app.
