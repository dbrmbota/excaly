# Use Cobra for CLI Command Parsing

## Status

Accepted

## Context

The CLI needs subcommands, flags, and help output, and it will grow over time.
The standard `flag` package would need custom code for subcommand dispatch and
help output.

## Decision

Use `github.com/spf13/cobra` for subcommand dispatch (`excaly open <file>`,
`excaly version`), flags (`--port`, `--no-open`), help output, and future
subcommands and shell completions.

## Consequences

- Idiomatic Go CLI behavior and easy addition of subcommands.
- Adds a small dependency tree.
