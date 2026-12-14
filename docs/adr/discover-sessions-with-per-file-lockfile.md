# Discover Sessions with a Per-File Lockfile and Bearer Control API

## Status

Accepted

## Context

Detached `open` servers and session-backed commands (`close`, `review wait`,
selection-aware `inspect`, live-tab `render`) must locate a file's server without
startup races or weakening `secure-localhost-with-loopback-and-origin-checks.md`.
Unix sockets hurt Windows portability; a second listener duplicates lifecycle.

## Decision

Store one `0600` file per canonical path at
`<os.UserCacheDir()>/excaly/sessions/<sha256>.json` (`0700` dir;
`EXCALY_CACHE_DIR` replaces the cache root) with version, PID, path, addr, URL,
token, and start time. Lock via `github.com/gofrs/flock`: startup takes
`Lock()`, probes `GET /api/health`, binds if dead, writes in-place (truncate +
write, never rename/unlink so the inode stays stable; truncate on clean
shutdown); readers take `RLock()`. Guard `/api/health` and `/api/control/*`
with `Host`, constant-time Bearer token, no cookies, and `403` on any `Origin`.

## Consequences

- Serializes concurrent `open`, self-heals via `/api/health`, and stays portable
  across macOS, Linux, and Windows.
- Reuses one loopback server, isolating cookies from control routes.
- Adds `gofrs/flock` and leaves empty descriptor files after clean shutdown.
