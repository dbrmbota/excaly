# Use Stdlib slog for Backend Logging

## Status

Accepted

## Context

Backend code must report warnings and debugging details, such as a watcher
falling back to polling, without mixing them into command output.

## Decision

Use Go's standard `log/slog` for all backend logging. Logs are a reporting and
debugging utility, separate from program output, written as text to `stderr`.
`slog` needs no dependency, records key-value fields, and filters by level.

The default level is `Warn`. `EXCALY_LOG_LEVEL` sets another level
(case-insensitive); an invalid value fails startup.

Pass the logger explicitly. The composition root creates one `*slog.Logger` and
gives it to each component by constructor or option. A component without a
logger discards its records. No code reads a global logger or changes
`slog.Default()`, so each component's logs can be captured in tests.

## Consequences

- No third-party logging package is needed.
- Only warnings and errors appear by default, so normal output stays clean.
- Output format and level are set in one place, the composition root.
