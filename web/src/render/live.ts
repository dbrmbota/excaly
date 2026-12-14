import type { RenderNotificationHandler } from "@/events/stream";
import type { ExportedImage, RenderInput } from "./export";
import { exportScene } from "./export";

const MAX_ERROR_BODY_BYTES = 4096;

export interface LiveRenderDeps {
  readonly fetchImpl?: typeof fetch;
  readonly exportImpl?: (input: RenderInput) => Promise<ExportedImage>;
}

export function createLiveRenderHandler({
  fetchImpl = (...args) => fetch(...args),
  exportImpl = exportScene,
}: LiveRenderDeps = {}): RenderNotificationHandler {
  const inFlight = new Set<string>();

  async function upload(
    url: string,
    headers: Record<string, string>,
    body: BodyInit,
    signal: AbortSignal,
  ): Promise<void> {
    try {
      await fetchImpl(url, {
        method: "POST",
        credentials: "same-origin",
        headers,
        body,
        signal,
      });
    } catch {
      // Delivery is uncertain, so the result is never re-sent.
    }
  }

  async function run(requestId: string, signal: AbortSignal): Promise<void> {
    const base = `/api/render/${encodeURIComponent(requestId)}`;
    const fail = (error: unknown) =>
      upload(
        `${base}/result`,
        { "Content-Type": "application/json" },
        boundedErrorBody(error),
        signal,
      );

    let input: RenderInput;
    try {
      const response = await fetchImpl(`${base}/input`, {
        method: "GET",
        credentials: "same-origin",
        cache: "no-store",
        signal,
      });
      if (response.status === 410) {
        return;
      }
      if (response.status !== 200) {
        throw new Error(`render input request returned ${response.status}`);
      }
      input = parseInput(await response.json());
    } catch (error) {
      if (!signal.aborted) {
        await fail(error);
      }
      return;
    }

    let image: ExportedImage;
    try {
      image = await exportImpl(input);
    } catch (error) {
      if (!signal.aborted) {
        await fail(error);
      }
      return;
    }
    // The SDK may finish after the request was retired or the editor unmounted.
    if (signal.aborted) {
      return;
    }
    await upload(
      `${base}/result`,
      {
        "Content-Type": image.blob.type,
        "X-Excaly-Width": String(image.width),
        "X-Excaly-Height": String(image.height),
      },
      image.blob,
      signal,
    );
  }

  return (requestId, signal) => {
    if (inFlight.has(requestId) || signal.aborted) {
      return;
    }
    inFlight.add(requestId);
    void run(requestId, signal).finally(() => inFlight.delete(requestId));
  };
}

function parseInput(body: unknown): RenderInput {
  const input = body as Partial<RenderInput> | null;
  const options = input?.options;
  if (
    !isRecord(input?.scene) ||
    !isRecord(options) ||
    (options.format !== "png" && options.format !== "svg") ||
    typeof options.scale !== "number" ||
    (options.background !== "scene" && options.background !== "transparent")
  ) {
    throw new Error("render input is malformed");
  }
  return input as RenderInput;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function boundedErrorBody(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  const characters = Array.from(text === "" ? "render failed" : text);
  const encode = (chars: readonly string[]) =>
    JSON.stringify({ error: chars.join("") });
  const size = (body: string) => new TextEncoder().encode(body).length;

  let body = encode(characters);
  if (size(body) <= MAX_ERROR_BODY_BYTES) {
    return body;
  }
  let low = 0;
  let high = characters.length;
  while (low < high) {
    const mid = Math.ceil((low + high) / 2);
    body = encode([...characters.slice(0, mid), "…"]);
    if (size(body) <= MAX_ERROR_BODY_BYTES) {
      low = mid;
    } else {
      high = mid - 1;
    }
  }
  return encode([...characters.slice(0, low), "…"]);
}
