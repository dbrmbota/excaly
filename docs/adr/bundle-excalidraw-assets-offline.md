# Bundle Excalidraw Assets for Offline Operation

## Status

Accepted

## Context

`excaly` promises that everything stays on the user's machine, and users may
work on air-gapped networks. By default, Excalidraw loads its fonts from a CDN,
which would break offline use.

## Decision

At build time, copy all fonts from `@excalidraw/excalidraw`'s `dist/prod/fonts`
into the embedded web bundle, including the Xiaolai CJK font, so CJK and Latin
text render offline. Set `window.EXCALIDRAW_ASSET_PATH` to the bundled path.
Default editor operation makes no external requests. A misconfigured path makes
Excalidraw silently fall back to the `esm.sh` CDN, so the offline check in
`use-playwright-for-real-binary-e2e-tests.md` must catch it.

## Consequences

- Works offline and in air-gapped setups, matching the local-only promise in
  `README.md`.
- Adds about 13 MB of fonts (about 12 MB from Xiaolai), so the binary grows to
  an estimated 25–30 MB.
- Adds a frontend build step that copies the assets into the bundle.
- On networked machines, a broken asset path can hide behind the CDN fallback.
