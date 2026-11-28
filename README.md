# excaly

`excaly` is a single local CLI tool that opens `.excalidraw` files in your
browser and keeps them in real-time, two-way sync with the file on disk. It is
built for visual collaboration with AI agents on the same diagram file.

## Quick Peek

```bash
excaly open architecture.excalidraw
```

`excaly` starts a local server on a random port and opens the file in your
browser using Excalidraw. Edits you make in the browser save straight to disk,
and edits made to the file on disk (for example by an AI agent) appear in the
browser right away. No manual export or import, and no cloud sync required.

## Why `excaly`?

Chat is a good way to talk to an AI coding agent, but it is weak for
architecture, flows, and spatial thinking. Developers and teams that work with
agents often need a better way to show structure.

`excaly` gives you a shared visual canvas for human and agent collaboration. A
`.excalidraw` file is a plain local file in your workspace, so your agent can
read and edit it directly while you sketch, annotate, and review in Excalidraw
at the same time.

Excalidraw supports many workflows. `excaly` focuses on one thing: effortless
concurrent editing of local files between you and your agent.

## Example Workflow

A typical session looks like this:

1. Open a diagram with `excaly open architecture.excalidraw`. The live canvas
   opens in your browser.
2. Ask your agent to draft an initial system architecture in that file. The
   boxes and arrows appear on screen as the agent writes them.
3. Mark up the canvas in Excalidraw. Add notes, sketch missing pieces,
   rearrange components, or cross out parts you want removed. Your changes save
   straight back to disk.
4. Tell your agent to review your markup and apply the changes. The updated
   diagram refreshes in your browser in real time.
5. Repeat until the design clicks. Keep the final `.excalidraw` file next to
   your code.

## What You Can Do With It

- **Iterative architecture & design sketching**: Draft, critique, and refine
  system diagrams together in real time.
- **Idea validation & design review**: Sketch a rough flow yourself and ask an
  agent to check the file for edge cases, missing components, or clearer
  structure.
- **Diagrams to documentation**: Turn a messy brainstorming canvas into clean
  Markdown docs, specs, or Mermaid diagrams.
- **Living repository diagrams**: Keep `.excalidraw` files in version control
  so humans and agents can inspect and update them as the code evolves.

## How It Works

- Runs as a single local CLI tool against any local `.excalidraw` file.
- Starts a lightweight localhost server on a random port and opens the
  Excalidraw editor in your default browser.
- Watches the file on disk and syncs changes automatically in both directions,
  between the browser and disk.
- Everything stays on your machine.

## License

Released under the [MIT License](./LICENSE).
