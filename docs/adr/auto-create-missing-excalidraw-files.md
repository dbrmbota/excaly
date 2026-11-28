# Auto-Create Missing Excalidraw Files on Open

## Status

Accepted

## Context

The `README.md` workflow starts with `excaly open <path>`, and an AI agent may
read or write the diagram right away. A missing file therefore needs to exist
at once. Creating missing parent directories was rejected because a typo in the
path could create stray folders.

## Decision

When `excaly open <path>` targets a missing file whose parent directory exists,
write a minimal valid `.excalidraw` JSON file to disk immediately. If the parent
directory does not exist, fail with an error.

## Consequences

- Matches the `README.md` workflow, so an agent can read and write the new file
  at once.
- Requiring an existing parent directory prevents path typos from creating
  stray folders.
