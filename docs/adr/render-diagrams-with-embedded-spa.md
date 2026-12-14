# Render Diagrams by Reusing the Embedded Excalidraw SPA

## Status

Accepted

## Context

Agents need pixel-accurate PNG and SVG renders (full or cropped via `--frame` /
`--elements`) to inspect layout. Re-implementing Rough.js and fonts in Go would
diverge visually; bundling Node, Playwright, or CDP breaks the single static
`CGO_ENABLED=0` binary.

## Decision

Reuse the embedded SPA (`embed-excalidraw-sdk.md`,
`bundle-excalidraw-assets-offline.md`) as a one-shot job runner isolated from
`SyncController`. With a live tab, send `POST /api/control/job` via SSE
(`event: spa-job`, extending `use-http-and-sse-for-sync-transport.md`), render
with `exportToBlob` / `exportToSvg` and bundled Excalifont, and post bytes to
`POST /api/jobs/{id}`. Without a tab, run an ephemeral `127.0.0.1:0` server and
launch local Chromium (`$EXCALY_BROWSER` or system/Playwright paths) headless at
`/?token=<secret>&autoJob=<id>`, awaiting `document.fonts.ready`.

## Consequences

- Pixel-identical offline renders (~50–150 ms live) with zero Node, Playwright
  runtime, or CDP library in the binary.
- Live-tab renders work in Chrome, Firefox, and Safari with no extra software.
- Headless fallback needs a local Chromium-family browser when no tab is open.
