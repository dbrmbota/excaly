# Render Diagrams by Reusing the Embedded Excalidraw SPA

## Status

Accepted

## Context

Agents need pixel-accurate PNG and SVG renders (full or cropped via `--frame` /
`--elements`). Re-implementing Rough.js and fonts in Go would diverge visually;
bundling Node, Playwright, or CDP breaks the single static `CGO_ENABLED=0`
binary.

## Decision

Reuse the embedded SPA (`embed-excalidraw-sdk.md`,
`bundle-excalidraw-assets-offline.md`) to export one fresh saved snapshot
offscreen, without touching editor state. With a live tab, send one render
request via SSE (extending `use-http-and-sse-for-sync-transport.md`); the tab
runs `exportToBlob` / `exportToSvg` with bundled Excalifont and posts the bytes
in the associated result POST. Without a tab, start an ephemeral `127.0.0.1:0`
server and launch local Chromium (`$EXCALY_BROWSER` or system/Playwright paths)
headless for the same export, awaiting `document.fonts.ready`.

## Consequences

- Pixel-identical offline renders (~50–150 ms live) with no Node, Playwright
  runtime, or CDP library.
- Live-tab renders work in Chrome, Firefox, and Safari with no extra software.
- Headless fallback needs a local Chromium-family browser when no tab is open.
