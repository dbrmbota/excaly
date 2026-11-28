# Use HTTP and Server-Sent Events for Sync Transport

## Status

Accepted

## Context

Sync needs two directions. Browser edits go up to disk, and disk changes come
down to the browser. WebSockets would add a full-duplex channel that this flow
does not need.

## Decision

Use `GET /api/file` to load the scene and its revision. Use a debounced (about
300 ms) `PUT /api/file` to save browser edits. Use `GET /api/events` as a
`text/event-stream` (Server-Sent Events) feed that pushes disk changes to the
browser. Do not use WebSockets.

## Consequences

- Uses only the standard library, and `EventSource` reconnects automatically.
- Clear HTTP status codes (`200`, `400`, `409`) report write results.
- A future need for full-duplex traffic would supersede this decision with
  WebSockets.
