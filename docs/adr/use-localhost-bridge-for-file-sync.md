# Use a Localhost Bridge for Two-Way Local File Sync

## Status

Accepted

## Context

A browser cannot read or write a local file on its own. The File System Access
API is Chromium-only and needs a file picker. Editors and agents often save by
rename.

## Decision

Run a localhost HTTP server that bridges the browser to the CLI-named file.
Resolve symlinks once on open. Watch the parent directory with `fsnotify`, plus
a stat-poll fallback (`mtime` and `size` every ~500 ms, then hash) for NFS, SMB,
FUSE, bind mounts, and WSL `/mnt/c`. Ignore own temp-file names in events. Save
atomically: write a temp file in the same directory, `Chmod` it to the original
mode, then `os.Rename`. Suppress self-write echoes by SHA-256 hash. Normalize
loaded scenes with `restore()`. After binding, open
`http://127.0.0.1:<port>/?token=<secret>` (not `localhost`), honoring `$BROWSER`
and `--no-open`. The token is exchanged for a cookie, per the secure-localhost ADR.

## Consequences

- Works the same in Chromium, Firefox, and Safari, with no file picker and an
  instant open from the CLI path.
- Keeps symlinks and file modes intact on save.
- Requires careful shutdown and echo suppression, plus a few poll wakeups.
