# Use Tailwind CSS for Web App Styling

## Status

Accepted

## Context

`excaly` adds a small UI around the editor: a layout wrapper, sync status
indicators, conflict and error banners, and overlays. This UI needs consistent
styling without changing the editor's own stylesheet.

## Decision

Style the app UI with Tailwind CSS through `@tailwindcss/vite`. Keep importing
`@excalidraw/excalidraw/index.css` for the editor itself.

## Consequences

- Fast, consistent utility-first styling with little CSS boilerplate. Unused
  styles are removed from the embedded bundle.
- CSS import and layer order must be checked, so Tailwind's base reset does
  not change Excalidraw's styles.
