# Discover Sessions with a Per-File Lockfile and Bearer Control API

## Status

Accepted

## Context

Detached `open` servers and CLI commands (`close`, `inspect`, `render`,
`verify`, `review wait`) must locate a file's server without startup races or
weakening `secure-localhost-with-loopback-and-origin-checks.md`. Unix sockets
hurt Windows portability; a second listener duplicates server lifecycle.

## Decision

Store one `0600` file per canonical path at
`<os.UserCacheDir()>/excaly/sessions/<sha256>.json` (`0700` dir;
`EXCALY_CACHE_DIR` overrides the cache root, giving
`<EXCALY_CACHE_DIR>/sessions/<sha256>.json`) with version, PID, path, addr,
URL, token, and start time.
Lock via `github.com/gofrs/flock`: startup takes `Lock()`, probes
`GET /api/health`, binds if dead, writes in-place (truncate + write, never
rename/unlink so the inode stays stable; truncate on clean shutdown); readers
take `RLock()`. Guard `/api/health` and `/api/control/*` on the same server
with `Host`, constant-time Bearer token, no cookies, and `403` on any `Origin`.

## Consequences

- Serializes concurrent `open`, self-heals via `/api/health`, and stays
  portable across macOS, Linux, and Windows.
- Reuses one loopback server while isolating cookies from control routes.
- Adds `gofrs/flock` and leaves empty descriptor files after clean shutdown.
