# Use `just` as the Local Task Runner

## Status

Accepted

## Context

Developers and coding agents need one set of commands that runs the Go and
frontend steps in the right order. The web build must finish before the Go
binary is built, so the order matters.

## Decision

Provide a root `justfile` with the recipes `build`, `dev`, `test`, `lint`,
`check`, and `clean`. The recipes run `pnpm --dir web ...` and `go ...`. A shared
`build-web` recipe builds `web/dist`. `build` runs it before `go build`, and
GoReleaser calls it too. `dev` is a shebang recipe that starts the Vite HMR
server and the Go server in the background with `trap 'kill 0' EXIT`, so both
stop together.

## Consequences

- Clean, readable recipe syntax, with parameters and clear errors.
- One `build-web` recipe keeps frontend build commands in one place.
- Requires `just` locally, in CI, and in release jobs.
- `just` has no process supervision, so a crashed child is not restarted.
