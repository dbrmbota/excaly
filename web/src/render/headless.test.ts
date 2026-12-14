import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ExportedImage, RenderInput } from "./export";
import { startHeadlessRender } from "./headless";

const input: RenderInput = {
  scene: { elements: [{ id: "a" }] },
  options: { format: "png", scale: 1, background: "scene" },
};

async function settle(): Promise<void> {
  for (let i = 0; i < 10; i += 1) {
    await Promise.resolve();
  }
  await new Promise((resolve) => setTimeout(resolve, 0));
}

describe("startHeadlessRender", () => {
  const originalAssetPath = window.EXCALIDRAW_ASSET_PATH;
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    delete window.EXCALIDRAW_ASSET_PATH;
  });

  afterEach(() => {
    if (originalAssetPath === undefined) {
      delete window.EXCALIDRAW_ASSET_PATH;
    } else {
      window.EXCALIDRAW_ASSET_PATH = originalAssetPath;
    }
    globalThis.EventSource = originalEventSource;
    document.body.innerHTML = "";
    vi.restoreAllMocks();
  });

  it("configures bundled assets, runs once with key headless, and avoids editor/SSE/sync APIs", async () => {
    const eventSourceSpy = vi.fn();
    globalThis.EventSource = eventSourceSpy as unknown as typeof EventSource;

    const fetchMock = vi.fn<typeof fetch>(async (_url, init) => {
      if (init?.method === "GET") {
        return new Response(JSON.stringify(input), { status: 200 });
      }
      return new Response(null, { status: 204 });
    });
    const exportMock = vi.fn<(inData: RenderInput) => Promise<ExportedImage>>(
      async () => ({
        blob: new Blob(["png"], { type: "image/png" }),
        width: 100,
        height: 50,
      }),
    );

    startHeadlessRender({ fetchImpl: fetchMock, exportImpl: exportMock });
    await settle();

    expect(window.EXCALIDRAW_ASSET_PATH).toBe("/bundle/excalidraw/");
    expect(exportMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[0][0]).toBe("/api/render/headless/input");
    expect(fetchMock.mock.calls[1][0]).toBe("/api/render/headless/result");
    expect(eventSourceSpy).not.toHaveBeenCalled();
    expect(document.getElementById("root")).toBeNull();
  });

  it("aborts via page-owned signal on pagehide and cleans up listeners", async () => {
    let capturedSignal: AbortSignal | undefined;
    let resolveFetch: (r: Response) => void = () => {};
    const fetchMock = vi.fn<typeof fetch>((_url, init) => {
      capturedSignal = init?.signal ?? undefined;
      return new Promise<Response>((resolve) => {
        resolveFetch = resolve;
      });
    });
    const exportMock = vi.fn<(inData: RenderInput) => Promise<ExportedImage>>();

    startHeadlessRender({ fetchImpl: fetchMock, exportImpl: exportMock });
    expect(capturedSignal).toBeDefined();
    expect(capturedSignal?.aborted).toBe(false);

    window.dispatchEvent(new Event("pagehide"));
    expect(capturedSignal?.aborted).toBe(true);

    resolveFetch(new Response(null, { status: 410 }));
    await settle();
    expect(exportMock).not.toHaveBeenCalled();
  });

  it("aborts via beforeunload while exporting", async () => {
    let resolveExport: (img: ExportedImage) => void = () => {};
    const fetchMock = vi.fn<typeof fetch>(async () => {
      return new Response(JSON.stringify(input), { status: 200 });
    });
    const exportMock = vi.fn<(inData: RenderInput) => Promise<ExportedImage>>(
      () =>
        new Promise((resolve) => {
          resolveExport = resolve;
        }),
    );

    startHeadlessRender({ fetchImpl: fetchMock, exportImpl: exportMock });
    await settle();

    window.dispatchEvent(new Event("beforeunload"));
    resolveExport({
      blob: new Blob(["png"], { type: "image/png" }),
      width: 10,
      height: 10,
    });
    await settle();

    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
