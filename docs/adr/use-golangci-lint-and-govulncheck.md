# Use `golangci-lint` and `govulncheck` for Go Checks

## Status

Accepted

## Context

The Go code handles files, concurrency, and a localhost server, so errors,
races, and security issues are costly. Separate tools run by hand are easy to
skip or to configure differently.

## Decision

Configure `.golangci.yml` for Go formatting, linting, and static analysis with
`golangci-lint`, including `gofmt`, `goimports`, `govet`, `errcheck`,
`staticcheck`, and `gosec`. Run `govulncheck ./...` to scan for known
vulnerabilities.

## Consequences

- Catches Go concurrency, error-handling, and security issues early, with one
  config file.
- Linter configuration needs occasional updates across Go releases.
