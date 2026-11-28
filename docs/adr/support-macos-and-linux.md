# Support macOS and Linux First

## Status

Accepted

## Context

`excaly` targets developers and AI coding agents working in local
workspaces, which mostly run on macOS, Linux, or WSL. Windows support would
add file-locking and atomic-rename edge cases and Windows CI runners, which
would delay the MVP.

## Decision

Officially support and ship binaries for macOS (`arm64`, `amd64`) and Linux
(`amd64`, `arm64`), used with modern Chromium, Firefox, and Safari browsers.
Defer Windows support until after v1, and keep the Go and filesystem code
portable so Windows can be added later.

## Consequences

- Covers the main developer and agent environments, including WSL, with a
  smaller build and test matrix.
- Windows users cannot use `excaly` in v1.
- Windows file-locking and rename behavior is not tested until Windows
  support is added.
