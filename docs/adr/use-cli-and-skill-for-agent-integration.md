# Use CLI Subcommands and a Portable Skill for Agent Integration

## Status

Accepted

## Context

Coding agents (`pi`, `claude-code`, `codex`, `opencode`, `omp`, and similar
tools) need to open, inspect, verify, render, and review diagrams alongside
humans. An MCP server adds protocol boilerplate and per-turn tool-schema token
overhead, and not all agents share one harness.

## Decision

Expose agent workflows as Cobra CLI subcommands (`open [--detach]`, `close`,
`inspect`, `verify`, `render`, `notes`, `review wait`), extending
`use-cobra-for-cli.md`. Agents read and edit `.excalidraw` files with native
file tools and inspect rendered images natively. Ship a portable
`skills/excaly/SKILL.md` documenting commands and Excalidraw authoring rules.
Never embed an LLM client or API keys in `excaly`. Do not build an MCP server;
keep the Go core independent of Cobra so another transport could wrap it later.

## Consequences

- Works across any shell-capable agent with zero MCP token overhead.
- Keeps `excaly` a single static Go binary with no LLM runtime or API keys.
- Agents without shell execution are not supported by this interface.
