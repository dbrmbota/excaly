# Use Go for CLI and Localhost Bridge Server

## Status

Accepted

## Context

`excaly` must run as a single binary with no runtime to install, start
quickly, and cross-compile easily for macOS and Linux. It also needs strong
concurrency for file watching and SSE fan-out. A Node or Bun-only stack was
rejected because users would need a JavaScript runtime installed.

## Decision

Implement the CLI and the localhost bridge server in Go. Build a single static
binary with `CGO_ENABLED=0`, and embed the web assets with `//go:embed`.

## Consequences

- Zero runtime install, fast startup, and simple cross-compilation for macOS
  and Linux.
- Strong concurrency primitives for file watching and SSE fan-out.
- Creates a polyglot repo (Go and TypeScript), unlike a Node or Bun-only
  stack.
