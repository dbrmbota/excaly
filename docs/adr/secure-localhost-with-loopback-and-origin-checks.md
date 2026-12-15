# Secure Localhost Server with Loopback Binding, Token, and Origin Checks

## Status

Accepted

## Context

Any web page the user visits could reach the local server through DNS rebinding
or a cross-site request. `127.0.0.1` is reachable by every local OS user, so on
a shared or remote Linux host another user could read or write the file. This
reverses the earlier rejection of a per-run token.

## Decision

Bind strictly to `127.0.0.1` on `:0` (or `--port`) with a per-run secret. The
CLI opens `http://127.0.0.1:<port>/?token=<secret>`; the server sets an
`HttpOnly; SameSite=Strict` cookie and redirects to `/`. The cookie guards
browser `GET`, `EventSource`, and mutations (`PUT`/`POST`/`DELETE`); `/api/health`
and `/api/control/*` use separate Bearer auth without cookies. Enforce `Host` on
all requests, allow missing `Origin` only on browser `GET`/`EventSource`, require
matching `Origin` on cookie mutations, and reject any `Origin` on Bearer routes.
Lock I/O to CLI-fixed diagram/sidecar paths and their lock/temp files.

## Consequences

- Strong protection against remote web pages, other OS users, and path traversal.
- Clean URLs after the first redirect and isolation between browser and control APIs.
- Does not isolate against untrusted processes running as the same OS user.
