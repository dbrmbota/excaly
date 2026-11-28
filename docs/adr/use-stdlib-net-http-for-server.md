# Use Go Standard Library `net/http` for the Localhost Server

## Status

Accepted

## Context

The local server exposes a small API: a few file and event endpoints. A
third-party router would add dependencies for little benefit.

## Decision

Implement the HTTP server and routing with Go's standard library `net/http`,
using Go 1.22+ method and path `ServeMux` patterns such as `GET /api/file`,
`PUT /api/file`, and `GET /api/events`. Do not use a third-party router.

## Consequences

- No external HTTP dependencies and minimal boilerplate for a small API.
- Middleware is written as thin `func(http.Handler) http.Handler` wrappers.
- Requires Go 1.22 or newer.
