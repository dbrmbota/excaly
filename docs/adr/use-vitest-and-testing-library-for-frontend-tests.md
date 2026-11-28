# Use Vitest and React Testing Library for Frontend Tests

## Status

Accepted

## Context

Most frontend bugs would sit in the sync logic and the status and conflict
notices. The Excalidraw canvas is hard to test directly, and tests that depend
on its internals would be brittle.

## Decision

Test the `web/` sync logic with Vitest and `@testing-library/react`: debounce,
`409` reload recovery, SSE reconnect, serialization, and write-back suppression
(a remote apply produces zero `PUT`s). Test the React UI states: status and
conflict notices, and the invalid-disk banner with its force-overwrite action.
Mock the Excalidraw canvas component.

## Consequences

- Reuses the Vite config, so tests run fast.
- Avoids brittle canvas internals in unit tests.
- Full canvas and offline asset behavior is verified in end-to-end tests.
