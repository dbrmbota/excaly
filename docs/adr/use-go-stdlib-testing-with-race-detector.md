# Use Go Standard Library `testing` with `-race`

## Status

Accepted

## Context

The file watcher and SSE code run concurrently, so data races are easy to
introduce and hard to spot by reading. Test tooling should add no dependencies.

## Decision

Write Go unit and integration tests with the standard `testing` package,
`net/http/httptest`, and `t.TempDir()`, with no third-party assertion framework.
Cover the file store, conflicts, echo suppression, `Host` and `Origin` checks,
per-run token and cookie auth, symlink and mode preservation on atomic rename,
read coalescing and invalid-disk state, the stat-poll fallback, and real
`fsnotify` and HTTP/SSE loops. Always run them with `go test -race ./...`.

## Consequences

- Zero test dependencies and strong data-race protection for the concurrent
  watcher and SSE code.
- Assertions are slightly more verbose than with `testify`.
