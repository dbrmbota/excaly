# Use React and Vite for the Web Frontend

## Status

Accepted

## Context

`@excalidraw/excalidraw` is a React component, so the editor UI must use
React. The Go binary embeds static files, so the app needs no server-side
rendering, which would add complexity that a local app does not need.

## Decision

Build the embedded browser UI as a React single-page app bundled with Vite
into `web/dist`. During local development, use Vite's dev proxy to reach the
Go server.

## Consequences

- Matches the React requirement of `@excalidraw/excalidraw`.
- Produces a static `web/dist/` directory for `//go:embed`, with no SSR
  complexity.
- Gives fast hot module replacement (HMR) in development.
