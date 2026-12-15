# excaly

Edit local `.excalidraw` files in your browser, in real-time two-way sync with disk — built for human and AI agent collaboration.

![Excalidraw editor displaying Storefront, API circled in red pen, Queue, Worker, and Orders DB, with top toolbar, Notes button, and Saved status badge](./docs/images/orders-canvas.png)

## Quick Start

`excaly` runs on macOS (`arm64`, `amd64`) and Linux (`amd64`, `arm64`).

```bash
brew install dbrmbota/tap/excaly
excaly open orders.excalidraw
```

Press `Ctrl+C` to stop the server. To run it in the background, pass `--detach` and stop it later with `excaly close orders.excalidraw`.

The review, inspect, verify, and render commands below require `excaly` v0.2. Run `excaly version` and `excaly --help` to verify what your installed binary supports.

<details>
<summary>GitHub Releases, checksums, PATH, and macOS quarantine</summary>

On macOS, `excaly` is not signed or notarized with an Apple Developer ID. If macOS blocks it from running, remove the quarantine attribute:

```bash
xattr -dr com.apple.quarantine "$(brew --prefix)/Caskroom/excaly"
```

To install without Homebrew, download `excaly_<version>_<os>_<arch>.tar.gz` from [GitHub Releases](https://github.com/dbrmbota/excaly/releases), verify it against `checksums.txt`, extract the archive, and place `excaly` on your `PATH`.

</details>

## Agent Skill

Ship the portable agent instructions from [`skills/excaly/SKILL.md`](./skills/excaly/SKILL.md). There is no automatic installer: copy the whole `skills/excaly/` folder (including `references/`) into your agent's skills directory, or pass `SKILL.md` directly to any shell-capable agent with `excaly` on `PATH`.

Example prompt:

> Use `excaly` to draw the Orders flow (`Storefront -> API -> Queue -> Worker`, with `Orders DB` below `API`) in `orders.excalidraw`. Verify, inspect, and render it to verify the layout, open it in my browser, and wait for my review.

## Review Walkthrough

1. Sketch or mark up the canvas in your browser and wait for **Saved**.
2. Select **API**, open **Notes**, click **Add Note** (or press `N`), enter `Rename API to Orders API.`, and click **Save Note**. Clicking any saved note later focuses and selects its target elements.

![Selected API box beside the docked Notes sidebar showing the note "Rename API to Orders API." and the Done Reviewing button](./docs/images/orders-review.png)

1. Have your agent wait for your verdict with `excaly review wait orders.excalidraw --json` (or omit `--json` for Markdown).
2. Click **Done Reviewing**, pick **Changes requested**, add an optional global note, and click **Submit review**. If no agent is waiting, use **Copy for Agent** to paste the review into chat, or start `review wait` and click **Try again** to resubmit.
3. Your agent rereads `orders.excalidraw`, renames **API** to **Orders API** while keeping your pen mark, and reruns `verify`, `inspect`, and `render`. Submitting a review does not clear notes; run `excaly notes clear` when you want to wipe them.

## CLI & JSON Schemas

| Command                                  | Purpose                                         | JSON Schema                                                                     |
| ---------------------------------------- | ----------------------------------------------- | ------------------------------------------------------------------------------- |
| `excaly open <file>`                     | Open or create a diagram with live two-way sync | —                                                                               |
| `excaly close <file>`                    | Stop the running server for a file              | —                                                                               |
| `excaly verify <file                     | -> [--json]`                                    | Check scene structure offline                                                   | [`verify.schema.json`](./skills/excaly/references/verify.schema.json) |
| `excaly inspect <file> [--json]`         | Summarize structure, live selection, and notes  | [`inspect.schema.json`](./skills/excaly/references/inspect.schema.json)         |
| `excaly render <file> -o <out> [--json]` | Export saved scene to PNG or SVG                | [`render.schema.json`](./skills/excaly/references/render.schema.json)           |
| `excaly notes list <file> [--json]`      | List stored canvas review notes                 | [`notes-list.schema.json`](./skills/excaly/references/notes-list.schema.json)   |
| `excaly notes clear <file> [--json]`     | Clear all stored notes for a diagram            | [`notes-clear.schema.json`](./skills/excaly/references/notes-clear.schema.json) |
| `excaly review wait <file> [--json]`     | Block until a browser review verdict arrives    | [`review-wait.schema.json`](./skills/excaly/references/review-wait.schema.json) |
| `excaly version`                         | Print version, commit, and build date           | —                                                                               |

**Browser requirements:** Live editing and live rendering use any modern browser opened by `excaly open`. When no tab is open for the file, `excaly render` launches a local headless Chrome or Chromium browser.

<details>
<summary>Flags and environment variables</summary>

- **`open <file>`**: Creates the file when its parent directory exists, or reuses an already-running session for that file. Runs in the foreground by default (`Ctrl+C` to stop) or in the background with `--detach`. Flags: `--port <int>` (`0` picks a free loopback port on `127.0.0.1`), `--no-open` (print the URL without launching a browser), `--notes-file <path>`.
- **`close <file>`**: Stops the running session for `<file>`.
- **`verify <file|-> [--json]`**: Offline structural checks on a saved file (`excaly verify orders.excalidraw`) or one complete scene from stdin (`excaly verify - --json < proposed.excalidraw`). Exit `0` = clean, `1` = findings on stdout, `2` = invocation or read error on stderr (no JSON).
- **`inspect <file>`**: Flags: `--selected` (active browser selection and viewport), `--frame <ID|name>` (exact ID or unique case-insensitive name), `--notes-file <path>`, `--json`.
- **`render <file> -o <image.png|image.svg>`**: Format follows the `-o` extension; destination directory must exist and existing files are replaced only on success. Flags: `--frame <ID|name>` **or** `--elements <ids>` (mutually exclusive; `--elements` is repeatable or comma-separated and includes bound text), `--scale <n>` (default `1`), `--background scene|transparent` (default `scene`), `--timeout <duration>` (`1ms`–`5m`, default `15s`), `--json`.
- **`notes list` / `notes clear <file>`**: Flags: `--json`, `--notes-file <path>`. By default notes live under `<user cache>/excaly/notes/<hash>.json`; repeat custom `--notes-file` on `open`, `inspect`, and `notes`.
- **`review wait <file>`**: Requires an active `excaly open` session (uses the session's notes file). Emits Markdown by default or JSON with `--json`. Flag: `--timeout <duration>` (`1ms`–`24h`, default `30m`).
- **`version`**: Prints version, commit, and build date.
- **Environment variables**:
  - `BROWSER`: Browser executable for `excaly open` URL opening (colon-separated list tried in order; optional `%s` URL placeholder).
  - `EXCALY_BROWSER`: Chrome or Chromium executable override for headless `excaly render`.
  - `EXCALY_CACHE_DIR`: Override the `excaly` cache root (session lookup and default notes storage).
  - `EXCALY_LOG_LEVEL`: Server log level — `debug`, `info`, `warn` (default), or `error`.

</details>

## License

Released under the [MIT License](./LICENSE).
