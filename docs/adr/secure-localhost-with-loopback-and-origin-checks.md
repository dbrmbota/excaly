# Secure Localhost Server with Loopback Binding, Token, and Origin Checks

## Status

Accepted

## Context

Any web page the user visits could reach the local server through DNS rebinding
or a cross-site request. `127.0.0.1` is reachable by every local OS user, so on
a shared or remote Linux host another user could read or write the file. This
reverses the earlier rejection of a per-run token.

## Decision

Bind strictly to `127.0.0.1` on an ephemeral port (`:0`, or `--port`). Generate a
high-entropy random secret per run. The CLI opens
`http://127.0.0.1:<port>/?token=<secret>`. The server validates the token, sets
an `HttpOnly; SameSite=Strict` session cookie, and redirects to `/`, which strips
the token from the URL bar and history. The cookie authenticates `GET`, `PUT`,
and `EventSource`. Enforce `Host` on all requests. Allow a missing `Origin` on
same-origin `GET` and `EventSource`, reject a mismatched `Origin`, and require a
matching `Origin` on `PUT`. Lock all file I/O to the CLI-opened path.

## Consequences

- Strong protection against remote web pages, other OS users, and path traversal.
- Clean URLs after the first redirect.
- Does not isolate against untrusted processes running as the same OS user.
