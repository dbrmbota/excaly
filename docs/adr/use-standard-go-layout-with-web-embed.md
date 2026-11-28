# Use Standard Go Layout with Direct `web/embed.go`

## Status

Accepted

## Context

`//go:embed` cannot reach parent directories, so the embedding file must sit
next to the built assets. Copying artifacts into a Go package was rejected.
`go test ./...` must work on a fresh checkout before the frontend is built.

## Decision

Structure the repository as `cmd/excaly/`, `internal/{cli,server,sync,browser}/`,
`web/`, and `docs/adr/`. `web/embed.go` uses `//go:embed all:dist`. The `all:`
prefix embeds the tracked `web/dist/.gitkeep` placeholder, which a plain embed
rejects. At startup, the server checks that `dist/index.html` exists in the
embedded FS and fails fast with a clear message if the frontend was not built.

## Consequences

- Avoids `//go:embed` parent-directory limits without copying build artifacts.
- Keeps `go test ./...` working on fresh checkouts and in Go-only CI jobs.
- A binary built without the frontend fails with a clear error, not a blank page.
